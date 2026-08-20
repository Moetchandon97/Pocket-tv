package main

import (
	"bytes"
	_ "embed"
	"image"
	_ "image/png"
)

//go:embed icon.png
var embeddedIconPNG []byte

type rgbaIcon struct {
	width, height int
	pixels        []uint32
}

var pocketTVIcon = decodeEmbeddedIcon()

func decodeEmbeddedIcon() *rgbaIcon {
	img, _, err := image.Decode(bytes.NewReader(embeddedIconPNG))
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	result := &rgbaIcon{width: bounds.Dx(), height: bounds.Dy(), pixels: make([]uint32, bounds.Dx()*bounds.Dy())}
	for y := 0; y < result.height; y++ {
		for x := 0; x < result.width; x++ {
			r, g, b, a := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			result.pixels[y*result.width+x] = uint32(b>>8) | uint32(g>>8)<<8 | uint32(r>>8)<<16 | uint32(a>>8)<<24
		}
	}
	return result
}

func (fb *framebuffer) colorAt(x, y int) uint32 {
	if x < 0 || y < 0 || x >= screenWidth || y >= screenHeight {
		return colorBG
	}
	if fb.flip {
		x, y = screenWidth-1-x, screenHeight-1-y
	}
	i := (y*screenWidth + x) * bytesPerPixel
	return uint32(fb.back[i]) | uint32(fb.back[i+1])<<8 | uint32(fb.back[i+2])<<16 | uint32(fb.back[i+3])<<24
}

func (fb *framebuffer) appIcon(x, y, width, height int) {
	if pocketTVIcon == nil || width <= 0 || height <= 0 {
		return
	}
	for dy := 0; dy < height; dy++ {
		sy := dy * pocketTVIcon.height / height
		for dx := 0; dx < width; dx++ {
			sx := dx * pocketTVIcon.width / width
			source := pocketTVIcon.pixels[sy*pocketTVIcon.width+sx]
			a := (source >> 24) & 0xff
			if a == 0 {
				continue
			}
			if a == 255 {
				fb.pixel(x+dx, y+dy, source)
				continue
			}
			dest := fb.colorAt(x+dx, y+dy)
			blend := func(shift uint) uint32 {
				s := (source >> shift) & 0xff
				d := (dest >> shift) & 0xff
				return ((s*a + d*(255-a)) / 255) << shift
			}
			fb.pixel(x+dx, y+dy, blend(0)|blend(8)|blend(16)|0xff000000)
		}
	}
}
