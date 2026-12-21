// Command icons renders the PWA PNG icons (same design as static/icon.svg).
// Run from the repo root: go run ./tools/icons
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
)

func main() {
	for _, size := range []int{192, 512} {
		if err := write(size, "internal/web/static/icon-"+itoa(size)+".png"); err != nil {
			log.Fatal(err)
		}
	}
}

func itoa(n int) string {
	if n == 192 {
		return "192"
	}
	return "512"
}

// coverage samples a shape at 4x4 points per pixel for anti-aliasing.
func coverage(x, y int, s float64, in func(u, v float64) bool) float64 {
	n := 0
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			u := (float64(x) + (float64(i)+.5)/4) / s * 512
			v := (float64(y) + (float64(j)+.5)/4) / s * 512
			if in(u, v) {
				n++
			}
		}
	}
	return float64(n) / 16
}

func write(size int, path string) error {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	s := float64(size)
	bg := color.NRGBA{0x23, 0x70, 0xcd, 255}
	rounded := func(u, v float64) bool { // full-bleed square (maskable safe) with rounded corners
		const r = 112.0
		cx, cy := math.Min(math.Max(u, r), 512-r), math.Min(math.Max(v, r), 512-r)
		return math.Hypot(u-cx, v-cy) <= r
	}
	ring := func(u, v float64) bool { d := math.Hypot(u-256, v-256); return d >= 132 && d <= 168 }
	arc := func(u, v float64) bool {
		if math.Hypot(u-256, v-256) < 132 || math.Hypot(u-256, v-256) > 168 {
			// round caps
			return math.Hypot(u-256, v-106) <= 18 || math.Hypot(u-406, v-256) <= 18
		}
		return u >= 256 && v <= 256
	}
	tri := func(u, v float64) bool { // (218,190) (218,322) (322,256)
		if u < 218 {
			return false
		}
		t := (u - 218) / (322 - 218)
		return t <= 1 && v >= 190+66*t && v <= 322-66*t
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			a := coverage(x, y, s, rounded)
			if a == 0 {
				continue
			}
			w := math.Max(coverage(x, y, s, arc), math.Max(coverage(x, y, s, tri), .3*coverage(x, y, s, ring)))
			mix := func(c uint8) uint8 { return uint8(float64(c)*(1-w) + 255*w) }
			img.Set(x, y, color.NRGBA{mix(bg.R), mix(bg.G), mix(bg.B), uint8(255 * a)})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
