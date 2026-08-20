//go:build linux

package main

import (
	"os"
	"syscall"
)

type linuxFramebufferDevice struct {
	file *os.File
	pix  []byte
}

func (d *linuxFramebufferDevice) close() error {
	if d.pix != nil {
		_ = syscall.Munmap(d.pix)
	}
	if d.file != nil {
		return d.file.Close()
	}
	return nil
}

func openFramebuffer(flip bool) (*framebuffer, error) {
	f, err := os.OpenFile("/dev/fb0", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	length := screenWidth * screenHeight * bytesPerPixel
	pix, err := syscall.Mmap(int(f.Fd()), 0, length, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	dev := &linuxFramebufferDevice{file: f, pix: pix}
	return &framebuffer{pix: pix, back: make([]byte, length), flip: flip, dev: dev}, nil
}
