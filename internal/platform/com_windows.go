package platform

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM without cgo: an interface pointer points at its method table, and a method is
// called with the pointer as its first argument. Method numbers are the order in the
// Windows SDK headers (uiautomationclient.h), inherited methods first.

var (
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procVariantClear     = oleaut32.NewProc("VariantClear")
	procSafeArrayDestroy = oleaut32.NewProc("SafeArrayDestroy")
)

type comObject struct{ vtbl *[256]uintptr }

// call runs method i of the interface and returns its HRESULT. What args point at stays in
// place until it returns (go:uintptrescapes): without that, a goroutine's stack moved between
// taking &out and the call, Windows wrote where it had been, and the program ended
// (2026-12-12). Every function that passes addresses on to Windows needs the mark
// (TestAddressesReachTheSystemWhole).
//
//go:uintptrescapes
func (o *comObject) call(i int, args ...uintptr) uintptr {
	return callMethod(o.vtbl[i], uintptr(unsafe.Pointer(o)), args)
}

//go:uintptrescapes
func callMethod(method, object uintptr, args []uintptr) uintptr {
	r, _, _ := syscall.SyscallN(method, append([]uintptr{object}, args...)...)
	return r
}

func (o *comObject) release() {
	if o != nil {
		o.call(2)
	}
}

func (o *comObject) addRef() { o.call(1) }

func (o *comObject) queryInterface(iid *windows.GUID) *comObject {
	var out *comObject
	if failed(o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))) {
		return nil
	}
	return out
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

var errNotEnabled = errors.New("the element is disabled")

func hrError(what string, hr uintptr) error {
	switch uint32(hr) {
	case 0x80040200:
		return fmt.Errorf("%s: %w", what, errNotEnabled)
	case 0x80040201:
		return fmt.Errorf("%s: the element is no longer there", what)
	case 0x80131505:
		return fmt.Errorf("%s: %w", what, ErrNoAnswer)
	case 0x80070005:
		return fmt.Errorf("%s: access denied (the app may run as administrator)", what)
	}
	return fmt.Errorf("%s failed (0x%08X)", what, uint32(hr))
}

var comOnce sync.Once

// comInit puts the process in the multithreaded apartment: one thread stays in it for the
// life of the process, so every other thread is in it too, and UI Automation's objects can
// be used from any goroutine.
func comInit() {
	comOnce.Do(func() {
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			procCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
			close(ready)
			select {}
		}()
		<-ready
	})
}

func newBSTR(s string) uintptr {
	r, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(utf16Ptr(s))))
	return r
}

func freeBSTR(b uintptr) {
	if b != 0 {
		procSysFreeString.Call(b)
	}
}

// bstrString reads a BSTR by its length prefix, so text with NUL characters stays whole.
func bstrString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n := *(*uint32)(unsafe.Add(p, -4)) / 2
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(p), n))
}

// variant is VARIANT on 64-bit Windows.
type variant struct {
	vt    uint16
	_     [3]uint16
	ptr   unsafe.Pointer
	extra uintptr
}

const (
	vtEmpty   = 0
	vtI4      = 3
	vtR8      = 5
	vtBSTR    = 8
	vtBool    = 11
	vtUnknown = 13
	vtI2      = 2
	vtArray   = 0x2000
)

func (v *variant) clear() { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

func (v *variant) str() string {
	if v.vt == vtBSTR {
		return bstrString(v.ptr)
	}
	return ""
}

func (v *variant) i4() int32 {
	switch v.vt {
	case vtI4:
		return *(*int32)(unsafe.Pointer(&v.ptr))
	case vtI2:
		return int32(*(*int16)(unsafe.Pointer(&v.ptr)))
	}
	return 0
}

func (v *variant) boolean() bool {
	return v.vt == vtBool && *(*int16)(unsafe.Pointer(&v.ptr)) != 0
}

func (v *variant) r8() (float64, bool) {
	if v.vt != vtR8 {
		return 0, false
	}
	return *(*float64)(unsafe.Pointer(&v.ptr)), true
}

// safeArray is SAFEARRAY with one dimension.
type safeArray struct {
	dims     uint16
	features uint16
	elemSize uint32
	locks    uint32
	data     unsafe.Pointer
	count    uint32
	lower    int32
}

// doubles reads a VT_ARRAY|VT_R8 value, such as a bounding rectangle.
func (v *variant) doubles() []float64 {
	if v.vt != vtArray|vtR8 || v.ptr == nil {
		return nil
	}
	sa := (*safeArray)(v.ptr)
	if sa.dims != 1 || sa.data == nil {
		return nil
	}
	return append([]float64(nil), unsafe.Slice((*float64)(sa.data), sa.count)...)
}

// ints reads a VT_ARRAY|VT_I4 value, such as a runtime id.
func (v *variant) ints() []int32 {
	if v.vt != vtArray|vtI4 || v.ptr == nil {
		return nil
	}
	sa := (*safeArray)(v.ptr)
	if sa.dims != 1 || sa.data == nil {
		return nil
	}
	return append([]int32(nil), unsafe.Slice((*int32)(sa.data), sa.count)...)
}

// intArray reads a SAFEARRAY of int32 returned directly (GetRuntimeId) and destroys it.
func intArray(p unsafe.Pointer) []int32 {
	if p == nil {
		return nil
	}
	defer procSafeArrayDestroy.Call(uintptr(p))
	sa := (*safeArray)(p)
	if sa.dims != 1 || sa.data == nil {
		return nil
	}
	return append([]int32(nil), unsafe.Slice((*int32)(sa.data), sa.count)...)
}
