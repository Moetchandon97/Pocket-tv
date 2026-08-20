package main

const (
	keyMenu  = 1
	keyL1    = 18
	keyR1    = 20
	keyStart = 28
	keyB     = 29
	keyX     = 42
	keyY     = 56
	keyA     = 57
	keyUp    = 103
	keyLeft  = 105
	keyRight = 106
	keyDown  = 108
)

type inputEvent struct{ code uint16 }
