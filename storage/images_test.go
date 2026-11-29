package storage_test

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/storage"
	"golang.org/x/image/bmp"
)

func TestImagePreviewContract(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  image.Point
		want image.Point // dimensions of the 200px preview
	}{
		{"Landscape", image.Pt(420, 210), image.Pt(200, 100)},
		{"Portrait", image.Pt(210, 420), image.Pt(100, 200)},
		{"Small", image.Pt(8, 4), image.Pt(8, 4)},
		{"Narrow", image.Pt(1, 420), image.Pt(1, 200)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rectangle{Max: tc.src})
			var src bytes.Buffer
			if err := png.Encode(&src, img); err != nil {
				t.Fatal(err)
			}
			previews, err := storage.GeneratePreviews(&src)
			if err != nil {
				t.Fatal(err)
			}
			if len(previews) != 6 {
				t.Fatalf("got %d previews, want 6", len(previews))
			}
			for _, size := range []int{200, 400, 600, 800, 1200, 1600} {
				cfg, err := jpeg.DecodeConfig(bytes.NewReader(previews[size]))
				if err != nil {
					t.Fatalf("preview %d: %v", size, err)
				}
				got := image.Pt(cfg.Width, cfg.Height)
				if size == 200 && got != tc.want || size >= 600 && got != tc.src || max(got.X, got.Y) > size {
					t.Errorf("preview %d has unexpected dimensions %v for %v", size, got, tc.src)
				}
			}
		})
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	for _, tc := range []struct {
		name   string
		encode func(*bytes.Buffer) error
	}{
		{"GIF", func(b *bytes.Buffer) error { return gif.Encode(b, img, nil) }},
		{"JPEG", func(b *bytes.Buffer) error { return jpeg.Encode(b, img, nil) }},
		{"BMP", func(b *bytes.Buffer) error { return bmp.Encode(b, img) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var src bytes.Buffer
			if err := tc.encode(&src); err != nil {
				t.Fatal(err)
			}
			previews, err := storage.GeneratePreviews(&src)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(previews[200]))
			if err != nil || cfg.Width != 2 || cfg.Height != 1 {
				t.Fatalf("preview = %dx%d, %v; want 2x1 JPEG", cfg.Width, cfg.Height, err)
			}
		})
	}
	t.Run("UnsupportedFormat", func(t *testing.T) {
		previews, err := storage.GeneratePreviews(strings.NewReader("not an image"))
		if !errors.Is(err, image.ErrFormat) || previews != nil {
			t.Errorf("got previews %v, error %v; want unsupported format", previews, err)
		}
	})
}
