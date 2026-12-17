package solver

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// gridStep picks a round spacing (in main-picture pixels) giving about 6-12
// lines across span.
func gridStep(span float64) float64 {
	for _, s := range []float64{2, 5, 10, 20, 25, 50, 100, 200} {
		if span/s <= 12 {
			return s
		}
	}
	return 500
}

// drawGrid overlays lines every step main-picture pixels on a zoomed picture
// of the main-picture rectangle (x0, y0, w, h), labelled with main-picture
// coordinates, so Claude can measure there and keep acting in main
// coordinates.
func drawGrid(pngData []byte, x0, y0, w, h float64) ([]byte, float64, error) {
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, 0, err
	}
	b := src.Bounds()
	img := image.NewRGBA(b)
	draw.Draw(img, b, src, b.Min, draw.Src)
	kx, ky := float64(b.Dx())/w, float64(b.Dy())/h
	step := gridStep(math.Max(w, h))
	line := color.RGBA{255, 0, 160, 255}
	bg := color.RGBA{255, 255, 255, 220}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(color.RGBA{180, 0, 110, 255}), Face: basicfont.Face7x13}
	label := func(px, py int, s string) {
		wid := d.MeasureString(s).Ceil()
		draw.Draw(img, image.Rect(px, py, px+wid+4, py+14), image.NewUniform(bg), image.Point{}, draw.Over)
		d.Dot = fixed.P(px+2, py+11)
		d.DrawString(s)
	}
	for v := math.Ceil(x0/step) * step; v <= x0+w; v += step {
		px := int((v - x0) * kx)
		for py := b.Min.Y; py < b.Max.Y; py++ {
			if py%6 < 4 {
				img.Set(px, py, line)
			}
		}
		label(px+2, 1, fmt.Sprintf("x%.0f", v))
	}
	for v := math.Ceil(y0/step) * step; v <= y0+h; v += step {
		py := int((v - y0) * ky)
		for px := b.Min.X; px < b.Max.X; px++ {
			if px%6 < 4 {
				img.Set(px, py, line)
			}
		}
		label(1, py+2, fmt.Sprintf("y%.0f", v))
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, 0, err
	}
	return out.Bytes(), step, nil
}
