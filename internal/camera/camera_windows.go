//go:build windows

// Package camera deals with Windows' own camera switches, which sit in front
// of anything the kiosk page asks for.
package camera

import (
	"golang.org/x/sys/windows/registry"
)

const (
	consent = `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\webcam`
	policy  = `SOFTWARE\Policies\Microsoft\Windows\AppPrivacy`

	forceDeny = 2
)

// Allow turns on camera access for this account and for desktop apps in it. A
// locked kiosk account cannot open Settings, so the hidden menu's camera
// switch is the only place an operator can give it.
func Allow() error {
	for _, path := range []string{consent, consent + `\NonPackaged`} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue("Value", "Allow")
		k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Blocked says what stops the camera for the whole device, which only an
// administrator can change. Empty means nothing does.
func Blocked() string {
	const fix = " Run scripts\\kioskmode.bat again as administrator."
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, consent, registry.QUERY_VALUE); err == nil {
		v, _, err := k.GetStringValue("Value")
		k.Close()
		if err == nil && v == "Deny" {
			return "Windows has the camera turned off for this device." + fix
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, policy, registry.QUERY_VALUE); err == nil {
		v, _, err := k.GetIntegerValue("LetAppsAccessCamera")
		k.Close()
		if err == nil && v == forceDeny {
			return "A Windows policy blocks the camera on this device." + fix
		}
	}
	return ""
}
