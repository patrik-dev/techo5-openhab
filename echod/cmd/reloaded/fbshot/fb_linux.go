//go:build linux

package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

const (
	fbioGetVScreenInfo = 0x4600
	fbioGetFScreenInfo = 0x4602
)

// readFB reads the framebuffer up to the end of its visible page, with its geometry and bytes per row.
func readFB() (buf []byte, v fbVar, line int, err error) {
	f, err := os.Open("/dev/graphics/fb0")
	if err != nil {
		if f, err = os.Open("/dev/fb0"); err != nil {
			return nil, v, 0, err
		}
	}
	defer f.Close()
	if err := ioctl(f.Fd(), fbioGetVScreenInfo, unsafe.Pointer(&v)); err != nil {
		return nil, v, 0, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	// fb_fix_screeninfo is 68 bytes on arm32 (80 on arm64): its two addresses are unsigned long. The
	// kernel copies its own size, so the buffer is the larger one.
	var fix [80]byte
	if err := ioctl(f.Fd(), fbioGetFScreenInfo, unsafe.Pointer(&fix)); err != nil {
		return nil, v, 0, fmt.Errorf("FBIOGET_FSCREENINFO: %w", err)
	}
	// id[16], smem_start (ulong), smem_len, type, type_aux, visual (u32), xpanstep, ypanstep,
	// ywrapstep, padding (u16), then line_length.
	ulong := int(unsafe.Sizeof(uint(0)))
	off := 16 + ulong + 4*4 + 2*4
	line = int(binary.LittleEndian.Uint32(fix[off:]))
	if line == 0 {
		line = int(v.XresVirtual) * 4
	}
	buf = make([]byte, (int(v.Yoffset)+int(v.Yres))*line)
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, v, 0, fmt.Errorf("read: %w", err)
	}
	return buf, v, line, nil
}

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}
