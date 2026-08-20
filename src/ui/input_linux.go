//go:build linux

package main

import (
	"encoding/binary"
	"io"
	"os"
)

func readInput(path string) (<-chan inputEvent, *os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan inputEvent, 64)
	go func() {
		defer close(ch)
		buf := make([]byte, 16)
		for {
			if _, err := io.ReadFull(f, buf); err != nil {
				return
			}
			typ := binary.LittleEndian.Uint16(buf[8:10])
			code := binary.LittleEndian.Uint16(buf[10:12])
			value := int32(binary.LittleEndian.Uint32(buf[12:16]))
			repeat := value == 2 && (code == keyUp || code == keyDown || code == keyLeft || code == keyRight)
			if typ == 1 && (value == 1 || repeat) {
				ch <- inputEvent{code: code}
			}
		}
	}()
	return ch, f, nil
}
