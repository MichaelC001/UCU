package script

import (
	"reflect"
	"unsafe"

	"modernc.org/libc"
	lib "modernc.org/libquickjs"
	"modernc.org/quickjs"
)

// trackRejections notes the promises that fail with nobody looking: a program that calls
// its async function without awaiting it would otherwise end as if all had gone well. The
// returned function gives the first such failure.
//
// The engine reports these to its host, but modernc.org/quickjs (0.28) passes that on to
// nobody, so this reaches into its VM for the runtime.
func trackRejections(vm *quickjs.VM) func() error {
	type value struct { // must match quickjs.Value's layout in modernc.org/quickjs
		vm *quickjs.VM
		v  lib.TJSValue
	}
	if unsafe.Sizeof(quickjs.Value{}) != unsafe.Sizeof(value{}) {
		panic("modernc.org/quickjs Value layout changed; update trackRejections")
	}
	key := func(promise lib.TJSValue) uint64 { return *(*uint64)(unsafe.Pointer(&promise.Fu)) }
	var order []uint64
	failed := map[uint64]quickjs.Value{}
	track := func(tls *libc.TLS, ctx uintptr, promise, reason lib.TJSValue, handled lib.TBOOL, _ uintptr) {
		if handled != 0 {
			delete(failed, key(promise))
			return
		}
		// Only kept here: reading it may run the program, which the VM allows from its own
		// calls alone.
		v := value{vm, lib.XDupValue(tls, ctx, reason)}
		order = append(order, key(promise))
		failed[key(promise)] = *(*quickjs.Value)(unsafe.Pointer(&v))
	}
	rtField := reflect.ValueOf(vm).Elem().FieldByName("runtime")
	if !rtField.IsValid() || rtField.IsNil() {
		panic("modernc.org/quickjs VM.runtime field changed; update trackRejections")
	}
	cRtField := rtField.Elem().FieldByName("cRuntime")
	if !cRtField.IsValid() || cRtField.Kind() != reflect.Uintptr {
		panic("modernc.org/quickjs runtime.cRuntime field changed; update trackRejections")
	}
	runtime := cRtField.Uint()
	tracker = track
	lib.XJS_SetHostPromiseRejectionTracker(nil, uintptr(runtime), cFunc(tracker), 0)
	return func() error {
		for _, k := range order {
			if v, ok := failed[k]; ok {
				return quickjs.ErrorFromValue(v)
			}
		}
		return nil
	}
}

// tracker keeps the function from being collected: the engine holds only its address.
var tracker any

// cFunc is a Go function as the translated C code calls it.
func cFunc(f any) uintptr { return (*[2]uintptr)(unsafe.Pointer(&f))[1] }
