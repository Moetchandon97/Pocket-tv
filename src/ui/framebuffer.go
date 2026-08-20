package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"unicode"
)

const (
	screenWidth   = 640
	screenHeight  = 480
	bytesPerPixel = 4
)

type framebuffer struct {
	pix  []byte
	back []byte
	flip bool
	dev  framebufferDevice
}

func newOffscreenFramebuffer() *framebuffer {
	return &framebuffer{back: make([]byte, screenWidth*screenHeight*bytesPerPixel)}
}

func rgb(r, g, b uint8) uint32 {
	return uint32(b) | uint32(g)<<8 | uint32(r)<<16 | 0xff<<24
}

func (fb *framebuffer) pixel(x, y int, c uint32) {
	if x < 0 || y < 0 || x >= screenWidth || y >= screenHeight {
		return
	}
	if fb.flip {
		x, y = screenWidth-1-x, screenHeight-1-y
	}
	i := (y*screenWidth + x) * bytesPerPixel
	fb.back[i], fb.back[i+1], fb.back[i+2], fb.back[i+3] = byte(c), byte(c>>8), byte(c>>16), byte(c>>24)
}

func (fb *framebuffer) rect(x, y, w, h int, c uint32) {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > screenWidth {
		w = screenWidth - x
	}
	if y+h > screenHeight {
		h = screenHeight - y
	}
	if w <= 0 || h <= 0 {
		return
	}
	for py := y; py < y+h; py++ {
		for px := x; px < x+w; px++ {
			fb.pixel(px, py, c)
		}
	}
}

func (fb *framebuffer) border(x, y, w, h, thickness int, c uint32) {
	fb.rect(x, y, w, thickness, c)
	fb.rect(x, y+h-thickness, w, thickness, c)
	fb.rect(x, y, thickness, h, c)
	fb.rect(x+w-thickness, y, thickness, h, c)
}

func (fb *framebuffer) clear(c uint32) { fb.rect(0, 0, screenWidth, screenHeight, c) }

func (fb *framebuffer) present() {
	if fb.pix != nil {
		copy(fb.pix, fb.back)
	}
}

func (fb *framebuffer) close() {
	if fb.dev != nil {
		_ = fb.dev.close()
	}
}

func (fb *framebuffer) savePNG(path string) error {
	img := image.NewRGBA(image.Rect(0, 0, screenWidth, screenHeight))
	for y := 0; y < screenHeight; y++ {
		for x := 0; x < screenWidth; x++ {
			sx, sy := x, y
			if fb.flip {
				sx, sy = screenWidth-1-x, screenHeight-1-y
			}
			i := (sy*screenWidth + sx) * bytesPerPixel
			img.SetRGBA(x, y, color.RGBA{R: fb.back[i+2], G: fb.back[i+1], B: fb.back[i], A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// The compact 5x7 font and framebuffer technique are adapted from PocketFeeds
// (MIT), with PocketTV-specific punctuation and Turkish glyphs added here.
var glyphs = map[rune][7]byte{
	'A': {14, 17, 17, 31, 17, 17, 17}, 'B': {30, 17, 17, 30, 17, 17, 30}, 'C': {14, 17, 16, 16, 16, 17, 14},
	'D': {30, 17, 17, 17, 17, 17, 30}, 'E': {31, 16, 16, 30, 16, 16, 31}, 'F': {31, 16, 16, 30, 16, 16, 16},
	'G': {14, 17, 16, 23, 17, 17, 15}, 'H': {17, 17, 17, 31, 17, 17, 17}, 'I': {14, 4, 4, 4, 4, 4, 14},
	'J': {7, 2, 2, 2, 18, 18, 12}, 'K': {17, 18, 20, 24, 20, 18, 17}, 'L': {16, 16, 16, 16, 16, 16, 31},
	'M': {17, 27, 21, 21, 17, 17, 17}, 'N': {17, 25, 21, 19, 17, 17, 17}, 'O': {14, 17, 17, 17, 17, 17, 14},
	'P': {30, 17, 17, 30, 16, 16, 16}, 'Q': {14, 17, 17, 17, 21, 18, 13}, 'R': {30, 17, 17, 30, 20, 18, 17},
	'S': {15, 16, 16, 14, 1, 1, 30}, 'T': {31, 4, 4, 4, 4, 4, 4}, 'U': {17, 17, 17, 17, 17, 17, 14},
	'V': {17, 17, 17, 17, 17, 10, 4}, 'W': {17, 17, 17, 21, 21, 21, 10}, 'X': {17, 17, 10, 4, 10, 17, 17},
	'Y': {17, 17, 10, 4, 4, 4, 4}, 'Z': {31, 1, 2, 4, 8, 16, 31},
	'0': {14, 17, 19, 21, 25, 17, 14}, '1': {4, 12, 4, 4, 4, 4, 14}, '2': {14, 17, 1, 2, 4, 8, 31},
	'3': {30, 1, 1, 14, 1, 1, 30}, '4': {2, 6, 10, 18, 31, 2, 2}, '5': {31, 16, 16, 30, 1, 1, 30},
	'6': {14, 16, 16, 30, 17, 17, 14}, '7': {31, 1, 2, 4, 8, 8, 8}, '8': {14, 17, 17, 14, 17, 17, 14},
	'9': {14, 17, 17, 15, 1, 1, 14}, ' ': {}, '?': {14, 17, 1, 2, 4, 0, 4}, '-': {0, 0, 0, 31, 0, 0, 0},
	'_': {0, 0, 0, 0, 0, 0, 31}, '.': {0, 0, 0, 0, 0, 12, 12}, ':': {0, 12, 12, 0, 12, 12, 0},
	'/': {1, 2, 2, 4, 8, 8, 16}, '(': {2, 4, 8, 8, 8, 4, 2}, ')': {8, 4, 2, 2, 2, 4, 8},
	'+': {0, 4, 4, 31, 4, 4, 0}, '!': {4, 4, 4, 4, 4, 0, 4}, '#': {10, 31, 10, 10, 31, 10, 0},
	'=': {0, 0, 31, 0, 31, 0, 0}, ',': {0, 0, 0, 0, 4, 4, 8}, '%': {17, 2, 4, 8, 16, 17, 0},
	'&': {12, 18, 20, 8, 21, 18, 13}, '@': {14, 17, 23, 21, 23, 16, 14},
	'Ç': {14, 17, 16, 16, 17, 14, 4}, 'Ğ': {10, 4, 14, 16, 23, 17, 15}, 'İ': {4, 0, 14, 4, 4, 4, 14},
	'Ö': {10, 0, 14, 17, 17, 17, 14}, 'Ş': {14, 16, 16, 14, 1, 30, 4}, 'Ü': {10, 0, 17, 17, 17, 17, 14},
}

var displayAliases = map[rune]rune{
	'Â': 'A', 'Á': 'A', 'À': 'A', 'Ä': 'A', 'Ã': 'A', 'Å': 'A',
	'É': 'E', 'È': 'E', 'Ê': 'E', 'Ë': 'E', 'Í': 'I', 'Ì': 'I', 'Î': 'I', 'Ï': 'I',
	'Ó': 'O', 'Ò': 'O', 'Ô': 'O', 'Õ': 'O', 'Ú': 'U', 'Ù': 'U', 'Û': 'U', 'Ñ': 'N',
}

func displayRunes(value string) []rune {
	value = strings.TrimSpace(value)
	out := make([]rune, 0, len(value))
	for _, r := range value {
		r = unicode.ToUpper(r)
		if alias, ok := displayAliases[r]; ok {
			r = alias
		}
		if _, ok := glyphs[r]; !ok {
			r = '?'
		}
		out = append(out, r)
	}
	return out
}

func textWidth(value string, scale int) int { return len(displayRunes(value)) * 6 * scale }

func truncateText(value string, maxRunes int) string {
	r := []rune(strings.TrimSpace(value))
	if len(r) <= maxRunes {
		return value
	}
	if maxRunes <= 3 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-3]) + "..."
}

func (fb *framebuffer) text(x, y, scale int, value string, c uint32) {
	for _, r := range displayRunes(value) {
		g := glyphs[r]
		for row, bits := range g {
			for col := 0; col < 5; col++ {
				if bits&(1<<uint(4-col)) != 0 {
					fb.rect(x+col*scale, y+row*scale, scale, scale, c)
				}
			}
		}
		x += 6 * scale
	}
}

func (fb *framebuffer) centeredText(center, y, scale int, value string, c uint32) {
	fb.text(center-textWidth(value, scale)/2, y, scale, value, c)
}
