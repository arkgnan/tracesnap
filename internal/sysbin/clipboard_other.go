//go:build !linux

package sysbin

import "fmt"

func CopyPNGToClipboardNative(pngBytes []byte) error {
	return fmt.Errorf("native GTK clipboard hanya untuk Linux")
}
