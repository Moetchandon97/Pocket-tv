//go:build !linux

package main

import (
	"errors"
	"os"
)

func readInput(string) (<-chan inputEvent, *os.File, error) {
	return nil, nil, errors.New("direct input is available only on Linux")
}
