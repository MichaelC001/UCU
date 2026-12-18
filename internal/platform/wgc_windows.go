package platform

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Window pictures through Windows.Graphics.Capture: what DWM composes for the window,
// covered or not. PrintWindow draws only the frame and background of windows whose
// content is composed on the GPU (Windows 11 Notepad, WinUI, UWP): tested 2026-12-12 on
// Windows 11 23H2. Method numbers are from the mingw-w64 headers d3d11.h and
// windows.graphics.capture.h, inherited methods first (IInspectable has six).

var (
	d3d11   = windows.NewLazySystemDLL("d3d11.dll")
	combase = windows.NewLazySystemDLL("combase.dll")

	procD3D11CreateDevice                    = d3d11.NewProc("D3D11CreateDevice")
	procCreateDirect3D11DeviceFromDXGIDevice = d3d11.NewProc("CreateDirect3D11DeviceFromDXGIDevice")
	procRoGetActivationFactory               = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString                  = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString                  = combase.NewProc("WindowsDeleteString")
)

var (
	iidDXGIDevice          = mustGUID("54ec77fa-1377-44e6-8c32-88fd5f44c84c")
	iidDirect3DDevice      = mustGUID("a37624ab-8d5f-4650-9d3e-9eae3d9bc670")
	iidCaptureItemInterop  = mustGUID("3628e81b-3cac-4c60-b7f4-23ce0e0c3356")
	iidCaptureItem         = mustGUID("79c3f95b-31f7-4ec2-a464-632ef5d30760")
	iidFramePoolStatics2   = mustGUID("589b103f-6bbc-5df5-a991-02e28b3b66d5")
	iidCaptureSession2     = mustGUID("2c39ae40-7d2e-5044-804e-8b6799d4cf9e")
	iidCaptureSession3     = mustGUID("f2cdd966-22ae-5ea1-9596-3a289344c3be")
	iidClosable            = mustGUID("30d5a829-7fa4-4026-83bb-d75bae4ea99e")
	iidDxgiInterfaceAccess = mustGUID("a9b3d012-3df2-4ee3-b8d1-8695f457d3c1")
	iidTexture2D           = mustGUID("6f15aaf2-d208-4e89-9ab4-489535d34f9c")
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

const (
	d3dDriverHardware   = 1
	d3dDriverWARP       = 5
	d3dBGRASupport      = 0x20
	d3dSDKVersion       = 7
	pixelFormatBGRA8    = 87 // DirectXPixelFormat.B8G8R8A8UIntNormalized
	d3dUsageStaging     = 3
	d3dCPUAccessRead    = 0x20000
	d3dMapRead          = 1
	vtCreateTexture2D   = 5
	vtMap               = 14
	vtUnmap             = 15
	vtCopyResource      = 47
	vtTextureGetDesc    = 10
	vtCreateForWindow   = 3
	vtItemSize          = 7
	vtCreateFreeThread  = 6
	vtTryGetNextFrame   = 7
	vtCreateSession     = 10
	vtStartCapture      = 6
	vtFrameSurface      = 6
	vtFrameContentSize  = 8
	vtPutCursorCapture  = 7
	vtPutBorderRequired = 7
	vtClose             = 6
	vtGetInterface      = 3
)

type texture2DDesc struct {
	width, height, mipLevels, arraySize, format uint32
	sampleCount, sampleQuality                  uint32
	usage, bindFlags, cpuAccess, miscFlags      uint32
}

type mappedSubresource struct {
	data       unsafe.Pointer
	rowPitch   uint32
	depthPitch uint32
}

var wgc struct {
	sync.Mutex // the device context serves one capture at a time
	ready      bool
	device     *comObject // ID3D11Device
	context    *comObject // ID3D11DeviceContext
	rtDevice   *comObject // IDirect3DDevice
	interop    *comObject // IGraphicsCaptureItemInterop
	pools      *comObject // IDirect3D11CaptureFramePoolStatics2
}

func wgcResetLocked() {
	wgc.ready = false
	for _, o := range []*comObject{wgc.pools, wgc.interop, wgc.rtDevice, wgc.context, wgc.device} {
		o.release()
	}
	wgc.pools, wgc.interop, wgc.rtDevice, wgc.context, wgc.device = nil, nil, nil, nil, nil
}

func wgcInitLocked() error {
	if wgc.ready {
		return nil
	}
	wgcResetLocked()
	comInit()
	for _, driver := range []uintptr{d3dDriverHardware, d3dDriverWARP} {
		hr, _, _ := procD3D11CreateDevice.Call(0, driver, 0, d3dBGRASupport, 0, 0, d3dSDKVersion,
			uintptr(unsafe.Pointer(&wgc.device)), 0, uintptr(unsafe.Pointer(&wgc.context)))
		if !failed(hr) {
			break
		}
	}
	if wgc.device == nil {
		wgcResetLocked()
		return errors.New("no Direct3D device for window capture")
	}
	dxgi := wgc.device.queryInterface(&iidDXGIDevice)
	var insp *comObject
	hr, _, _ := procCreateDirect3D11DeviceFromDXGIDevice.Call(uintptr(unsafe.Pointer(dxgi)), uintptr(unsafe.Pointer(&insp)))
	dxgi.release()
	if failed(hr) || insp == nil {
		wgcResetLocked()
		return hrError("wrapping the Direct3D device", hr)
	}
	wgc.rtDevice = insp.queryInterface(&iidDirect3DDevice)
	insp.release()
	wgc.interop = activationFactory("Windows.Graphics.Capture.GraphicsCaptureItem", &iidCaptureItemInterop)
	wgc.pools = activationFactory("Windows.Graphics.Capture.Direct3D11CaptureFramePool", &iidFramePoolStatics2)
	if wgc.rtDevice == nil || wgc.interop == nil || wgc.pools == nil {
		wgcResetLocked()
		return errors.New("window capture is not available on this Windows")
	}
	wgc.ready = true
	return nil
}

func wgcDeviceLost(hr uintptr) bool {
	switch uint32(hr) {
	case 0x887A0005, // DXGI_ERROR_DEVICE_REMOVED
		0x887A0006, // DXGI_ERROR_DEVICE_HUNG
		0x887A0007, // DXGI_ERROR_DEVICE_RESET
		0x887A0020: // DXGI_ERROR_DRIVER_INTERNAL_ERROR
		return true
	}
	return false
}

func activationFactory(class string, iid *windows.GUID) *comObject {
	name, _ := windows.UTF16FromString(class)
	var hs uintptr
	if hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&hs))); failed(hr) {
		return nil
	}
	defer procWindowsDeleteString.Call(hs)
	var f *comObject
	if hr, _, _ := procRoGetActivationFactory.Call(hs, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f))); failed(hr) {
		return nil
	}
	return f
}

// closeAndRelease closes a WinRT object (session, pool) and drops the reference.
func closeAndRelease(o *comObject) {
	if o == nil {
		return
	}
	if c := o.queryInterface(&iidClosable); c != nil {
		c.call(vtClose)
		c.release()
	}
	o.release()
}

// wgcCapture returns the window's composed picture as top-down BGRA rows, and its size.
// The capture runs without the yellow border, so only Windows versions that allow that
// (Windows 11) use it. If the Direct3D device is lost (sleep/resume or driver reset), the
// device is recreated once.
func wgcCapture(h hwnd) ([]byte, int, int, error) {
	wgc.Lock()
	defer wgc.Unlock()
	for attempt := 0; attempt < 2; attempt++ {
		if err := wgcInitLocked(); err != nil {
			return nil, 0, 0, err
		}
		out, w, ht, hr, err := wgcCaptureOnce(h)
		if err == nil || attempt == 1 || !wgcDeviceLost(hr) {
			return out, w, ht, err
		}
		wgcResetLocked()
	}
	return nil, 0, 0, errors.New("window capture failed")
}

func wgcCaptureOnce(h hwnd) ([]byte, int, int, uintptr, error) {
	var item *comObject
	if hr := wgc.interop.call(vtCreateForWindow, uintptr(h), uintptr(unsafe.Pointer(&iidCaptureItem)), uintptr(unsafe.Pointer(&item))); failed(hr) || item == nil {
		return nil, 0, 0, hr, hrError("window capture", hr)
	}
	defer item.release()
	var size [2]int32
	item.call(vtItemSize, uintptr(unsafe.Pointer(&size)))
	if size[0] <= 0 || size[1] <= 0 {
		return nil, 0, 0, 0, errors.New("the window has no picture")
	}
	packed := uintptr(uint32(size[0])) | uintptr(uint32(size[1]))<<32 // SizeInt32 by value
	var pool *comObject
	if hr := wgc.pools.call(vtCreateFreeThread, uintptr(unsafe.Pointer(wgc.rtDevice)), pixelFormatBGRA8, 1, packed, uintptr(unsafe.Pointer(&pool))); failed(hr) || pool == nil {
		return nil, 0, 0, hr, hrError("window capture", hr)
	}
	defer closeAndRelease(pool)
	var session *comObject
	if hr := pool.call(vtCreateSession, uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&session))); failed(hr) || session == nil {
		return nil, 0, 0, hr, hrError("window capture", hr)
	}
	defer closeAndRelease(session)
	s3 := session.queryInterface(&iidCaptureSession3)
	if s3 == nil {
		return nil, 0, 0, 0, errors.New("window capture would show a border on this Windows")
	}
	s3.call(vtPutBorderRequired, 0)
	s3.release()
	if s2 := session.queryInterface(&iidCaptureSession2); s2 != nil {
		s2.call(vtPutCursorCapture, 0)
		s2.release()
	}
	if hr := session.call(vtStartCapture); failed(hr) {
		return nil, 0, 0, hr, hrError("window capture", hr)
	}
	var frame *comObject
	for deadline := time.Now().Add(time.Second); frame == nil; time.Sleep(5 * time.Millisecond) {
		pool.call(vtTryGetNextFrame, uintptr(unsafe.Pointer(&frame)))
		if frame == nil && time.Now().After(deadline) {
			return nil, 0, 0, 0, errors.New("the window sent no picture (it may be on another desktop)")
		}
	}
	defer closeAndRelease(frame)
	var content [2]int32
	frame.call(vtFrameContentSize, uintptr(unsafe.Pointer(&content)))
	var surface *comObject
	frame.call(vtFrameSurface, uintptr(unsafe.Pointer(&surface)))
	if surface == nil {
		return nil, 0, 0, 0, errors.New("the window's picture has no surface")
	}
	defer surface.release()
	access := surface.queryInterface(&iidDxgiInterfaceAccess)
	if access == nil {
		return nil, 0, 0, 0, errors.New("the window's picture cannot be read")
	}
	defer access.release()
	var tex *comObject
	if hr := access.call(vtGetInterface, uintptr(unsafe.Pointer(&iidTexture2D)), uintptr(unsafe.Pointer(&tex))); failed(hr) || tex == nil {
		return nil, 0, 0, hr, hrError("reading the window's picture", hr)
	}
	defer tex.release()
	var desc texture2DDesc
	tex.call(vtTextureGetDesc, uintptr(unsafe.Pointer(&desc)))
	desc.mipLevels, desc.arraySize, desc.sampleCount, desc.sampleQuality = 1, 1, 1, 0
	desc.usage, desc.bindFlags, desc.cpuAccess, desc.miscFlags = d3dUsageStaging, 0, d3dCPUAccessRead, 0
	var staging *comObject
	if hr := wgc.device.call(vtCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&staging))); failed(hr) || staging == nil {
		return nil, 0, 0, hr, hrError("reading the window's picture", hr)
	}
	defer staging.release()
	wgc.context.call(vtCopyResource, uintptr(unsafe.Pointer(staging)), uintptr(unsafe.Pointer(tex)))
	var m mappedSubresource
	if hr := wgc.context.call(vtMap, uintptr(unsafe.Pointer(staging)), 0, d3dMapRead, 0, uintptr(unsafe.Pointer(&m))); failed(hr) {
		return nil, 0, 0, hr, hrError("reading the window's picture", hr)
	}
	defer wgc.context.call(vtUnmap, uintptr(unsafe.Pointer(staging)), 0)
	w, ht := min(int(content[0]), int(desc.width)), min(int(content[1]), int(desc.height))
	if w <= 0 || ht <= 0 {
		return nil, 0, 0, 0, errors.New("the window has no picture")
	}
	out := make([]byte, w*ht*4)
	for y := 0; y < ht; y++ {
		copy(out[y*w*4:(y+1)*w*4], unsafe.Slice((*byte)(unsafe.Add(m.data, y*int(m.rowPitch))), w*4))
	}
	return out, w, ht, 0, nil
}
