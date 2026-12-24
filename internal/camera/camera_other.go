//go:build !windows

package camera

// Allow and Blocked have nothing to do here: the browser asks by itself.
func Allow() error { return nil }

func Blocked() string { return "" }
