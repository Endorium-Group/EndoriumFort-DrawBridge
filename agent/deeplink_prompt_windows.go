package main

import (
	"strings"

	"golang.org/x/sys/windows"
)

// nativeConfirmDialog asks in a Windows message box, "No" by default.
func nativeConfirmDialog(title, text string) (ok, available bool) {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return false, false
	}
	m, err := windows.UTF16PtrFromString(strings.TrimSpace(text) + "\n\nOuvrir cette connexion ?")
	if err != nil {
		return false, false
	}
	const flags = windows.MB_YESNO | windows.MB_ICONWARNING | windows.MB_DEFBUTTON2 | windows.MB_SETFOREGROUND | windows.MB_TOPMOST
	ret, err := windows.MessageBox(0, m, t, flags)
	if ret == 0 && err != nil {
		return false, false
	}
	return ret == 6 /* IDYES */, true
}
