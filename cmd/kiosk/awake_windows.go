package main

import (
	"log"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stayAwake keeps the screen on for as long as the window is open. The first
// touch on a sleeping screen only wakes it, which reads as a stand that ignores
// people. scripts\kioskmode.ps1 sets this too, on the stands it was run on.
func stayAwake() {
	const continuous, systemRequired, displayRequired = 0x80000000, 0x1, 0x2
	if r, _, err := setExecutionState.Call(continuous | systemRequired | displayRequired); r == 0 {
		log.Printf("keep the screen on: %v", err)
	}
}

// stayDrawn stops the browser pausing a page it believes is covered. It can go
// on believing that after the screen slept or something passed in front, and
// then shows a still picture that answers no touch.
func stayDrawn() {
	const name = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"
	args := strings.TrimSpace(os.Getenv(name) + " --disable-features=CalculateNativeWinOcclusion" +
		" --disable-backgrounding-occluded-windows --disable-renderer-backgrounding")
	if err := os.Setenv(name, args); err != nil {
		log.Printf("browser settings: %v", err)
	}
}

// source is the address the view is on, empty when it will not say.
func (h *host) source() string {
	controller := unsafe.Pointer(h.view.GetController())
	if controller == nil {
		return ""
	}
	var webView unsafe.Pointer
	if r := comCall(controller, controllerGetWebView, uintptr(unsafe.Pointer(&webView))); int32(r) < 0 || webView == nil {
		return ""
	}
	defer comCall(webView, iunknownRelease)
	var uri *uint16
	if r := comCall(webView, webViewGetSource, uintptr(unsafe.Pointer(&uri))); int32(r) < 0 || uri == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(uri))
	return windows.UTF16PtrToString(uri)
}
