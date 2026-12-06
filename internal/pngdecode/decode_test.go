package pngdecode

import (
	"bytes"
	"image"
	"image/color"
	stdpng "image/png"
	"sync"
	"testing"
	"time"

	woozypng "github.com/woozymasta/png"
)

func TestDecodeConcurrent(t *testing.T) {
	raw := testPNG(t)
	want, err := woozypng.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("reference decode: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan struct {
		equal bool
		err   error
	}, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := Decode(bytes.NewReader(raw))
			results <- struct {
				equal bool
				err   error
			}{equal: err == nil && imagesEqual(want, got), err: err}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(results)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("concurrent decodes did not complete")
	}
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent decode: %v", result.err)
		}
		if !result.equal {
			t.Fatal("concurrent decode pixels differ from reference")
		}
	}
}

func testPNG(tb testing.TB) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2560, 4))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			img.SetRGBA(x, y, color.RGBA{R: byte(x), G: byte(y), B: byte(x + y), A: 255})
		}
	}
	var raw bytes.Buffer
	if err := stdpng.Encode(&raw, img); err != nil {
		tb.Fatalf("encode PNG: %v", err)
	}
	return raw.Bytes()
}

func imagesEqual(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				return false
			}
		}
	}
	return true
}
