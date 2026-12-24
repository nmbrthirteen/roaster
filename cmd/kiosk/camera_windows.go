//go:build windows

package main

import (
	"log"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The view refuses every permission a page asks for. The WebView2 binding
// cannot make an exception for one: it reads the kind of permission into a
// copy, so it always sees "unknown". This adds a second handler, which
// WebView2 calls after the binding's, and the last answer stands.

// Places in the WebView2 COM tables, counted from IUnknown's three.
const (
	controllerGetWebView = 25 // ICoreWebView2Controller::get_CoreWebView2
	webViewGetSource     = 4  // ICoreWebView2::get_Source
	webViewAddPermission = 23 // ICoreWebView2::add_PermissionRequested
	permissionGetURI     = 3  // ICoreWebView2PermissionRequestedEventArgs
	permissionGetKind    = 4
	permissionPutState   = 7
	permissionKindCamera = 2
	permissionStateAllow = 1
	errNoInterface       = 0x80004002
	iunknownRelease      = 2
)

type permissionHandler struct {
	vtbl *[4]uintptr
	home string
}

// answering keeps the handler alive: WebView2 holds a pointer Go cannot see.
var answering *permissionHandler

// comCall calls one entry of a COM object's table. The pragma keeps variables
// whose addresses are passed as numbers off the stack, which can move.
//
//go:uintptrescapes
func comCall(object unsafe.Pointer, place int, args ...uintptr) uintptr {
	table := *(*unsafe.Pointer)(object)
	proc := *(*uintptr)(unsafe.Add(table, uintptr(place)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(proc, append([]uintptr{uintptr(object)}, args...)...)
	return r
}

// allowCamera lets the stand's own page use the camera and nothing else. A
// venue's Wi-Fi sign-in page opens in this same view and must not get it.
func (h *host) allowCamera() {
	controller := unsafe.Pointer(h.view.GetController())
	if controller == nil {
		log.Printf("camera: the view has no controller")
		return
	}
	var webView unsafe.Pointer
	if r := comCall(controller, controllerGetWebView, uintptr(unsafe.Pointer(&webView))); int32(r) < 0 || webView == nil {
		log.Printf("camera: no view to ask, %08x", uint32(r))
		return
	}
	defer comCall(webView, iunknownRelease)

	answering = &permissionHandler{home: h.s.url, vtbl: &[4]uintptr{
		windows.NewCallback(func(this, iid unsafe.Pointer, out *unsafe.Pointer) uintptr {
			if out != nil {
				*out = nil
			}
			return errNoInterface
		}),
		windows.NewCallback(func(this unsafe.Pointer) uintptr { return 1 }),
		windows.NewCallback(func(this unsafe.Pointer) uintptr { return 1 }),
		windows.NewCallback(answerPermission),
	}}
	var token int64
	if r := comCall(webView, webViewAddPermission, uintptr(unsafe.Pointer(answering)), uintptr(unsafe.Pointer(&token))); int32(r) < 0 {
		log.Printf("camera: could not listen for the request, %08x", uint32(r))
	}
}

func answerPermission(this *permissionHandler, sender, args unsafe.Pointer) uintptr {
	var kind uint32
	if r := comCall(args, permissionGetKind, uintptr(unsafe.Pointer(&kind))); int32(r) < 0 || kind != permissionKindCamera {
		return 0
	}
	var uri *uint16
	if r := comCall(args, permissionGetURI, uintptr(unsafe.Pointer(&uri))); int32(r) < 0 || uri == nil {
		return 0
	}
	asker := windows.UTF16PtrToString(uri)
	windows.CoTaskMemFree(unsafe.Pointer(uri))
	if !sameOrigin(asker, this.home) {
		log.Printf("camera: refused %s", asker)
		return 0
	}
	if r := comCall(args, permissionPutState, permissionStateAllow); int32(r) < 0 {
		log.Printf("camera: could not allow it, %08x", uint32(r))
	}
	return 0
}
