//go:build !linux

package main

import "errors"

func openFramebuffer(bool) (*framebuffer, error) {
	return nil, errors.New("direct framebuffer is available only on Linux")
}
