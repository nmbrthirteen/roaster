//go:build windows

package main

import (
	"errors"
	"log"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// Three fingers down on a touchscreen shows the Windows desktop, three up
// shows every window. scripts\kioskmode.ps1 turns those gestures off for the
// account it locks, but a stand updated from its menu never runs that script
// again, so the app does it too and puts the setting back when it closes.
const (
	desktopKey   = `Control Panel\Desktop`
	gestureValue = "TouchGestureSetting"

	ownKey        = `Software\Upgaming\Roaster`
	gestureBefore = "TouchGestureBefore"
	gestureUnset  = 2 // there was no value, which Windows reads as on
)

// quietGestures notes what the setting was before changing it, in the registry
// rather than in memory, so a crash does not lose it.
func quietGestures() {
	desktop, err := registry.OpenKey(registry.CURRENT_USER, desktopKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	defer desktop.Close()

	was, _, err := desktop.GetIntegerValue(gestureValue)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		was = gestureUnset
	case err != nil:
		log.Printf("touch gestures: %v", err)
		return
	case was == 0:
		return
	}

	own, _, err := registry.CreateKey(registry.CURRENT_USER, ownKey, registry.SET_VALUE)
	if err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	defer own.Close()
	if err := own.SetDWordValue(gestureBefore, uint32(was)); err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	if err := desktop.SetDWordValue(gestureValue, 0); err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	log.Printf("three-finger gestures turned off")
	go tellWindows()
}

func restoreGestures() {
	own, err := registry.OpenKey(registry.CURRENT_USER, ownKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return // nothing was changed
	}
	defer own.Close()
	was, _, err := own.GetIntegerValue(gestureBefore)
	if err != nil {
		return
	}
	desktop, err := registry.OpenKey(registry.CURRENT_USER, desktopKey, registry.SET_VALUE)
	if err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	defer desktop.Close()
	if was == gestureUnset {
		err = desktop.DeleteValue(gestureValue)
	} else {
		err = desktop.SetDWordValue(gestureValue, uint32(was))
	}
	if err != nil {
		log.Printf("touch gestures: %v", err)
		return
	}
	if err := own.DeleteValue(gestureBefore); err != nil {
		log.Printf("touch gestures: %v", err)
	}
	tellWindows()
}

// tellWindows announces the change. A Windows build that only reads the
// setting at sign-in picks it up then; until it does, bringBack covers it.
func tellWindows() {
	const everyWindow, abortIfHung = 0xFFFF, 0x0002
	sendMessageTimeout.Call(everyWindow, wmSettingChange, 0,
		uintptr(unsafe.Pointer(utf16(desktopKey))), abortIfHung, 500, 0)
}

// stayInFront catches what a minimise message does not: the desktop or Task
// View raised over a window that was never minimised.
func (h *host) stayInFront() {
	if h.s.window {
		return
	}
	if r, _, _ := isIconic.Call(h.hwnd); r != 0 || shellInFront() {
		h.bringBack()
	}
}

func shellInFront() bool {
	hwnd, _, _ := getForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var name [64]uint16
	n, _, _ := getClassName.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	switch syscall.UTF16ToString(name[:n]) {
	case "Progman", "WorkerW", // the desktop
		"XamlExplorerHostIslandWindow", "MultitaskingViewFrame": // Task View
		return true
	}
	return false
}

// bringBack puts the stand over everything again. Going topmost for a moment
// is what works when Windows refuses the focus to a background window.
func (h *host) bringBack() {
	const (
		noTopmost = ^uintptr(1) // -2
		topmost   = ^uintptr(0) // -1
		keepRect  = 0x0001 | 0x0002
	)
	if r, _, _ := isIconic.Call(h.hwnd); r != 0 {
		showWindow.Call(h.hwnd, swRestore)
	}
	setWindowPos.Call(h.hwnd, topmost, 0, 0, 0, 0, keepRect)
	setWindowPos.Call(h.hwnd, noTopmost, 0, 0, 0, 0, keepRect)
	setForegroundWindow.Call(h.hwnd)
}
