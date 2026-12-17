package solver

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestGridStep(t *testing.T) {
	for _, c := range []struct{ span, want float64 }{{20, 2}, {100, 10}, {240, 20}, {600, 50}, {900, 100}} {
		if got := gridStep(c.span); got != c.want {
			t.Errorf("gridStep(%v) = %v, want %v", c.span, got, c.want)
		}
	}
}

func TestDrawGridKeepsSize(t *testing.T) {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 900, 450)))
	out, step, err := drawGrid(b.Bytes(), 100, 50, 200, 100)
	if err != nil || step != 20 {
		t.Fatalf("step %v err %v", step, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 900 || cfg.Height != 450 {
		t.Fatalf("size %dx%d err %v", cfg.Width, cfg.Height, err)
	}
}
