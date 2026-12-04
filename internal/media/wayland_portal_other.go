//go:build !linux

package media

import (
	"fmt"
	"os"
)

type PortalScreenCastSession struct {
	NodeID     uint32
	PipeWireFD int
	fdFile     *os.File
}

func OpenWaylandScreenCast() (*PortalScreenCastSession, error) {
	return nil, fmt.Errorf("Wayland ScreenCast Portal hanya tersedia di Linux")
}

func (s *PortalScreenCastSession) Close() {}
