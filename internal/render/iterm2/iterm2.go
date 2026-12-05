// Package iterm2 emits the iTerm2 OSC 1337 File= inline-image protocol.
//
// Renderer encodes a Frame as JPEG (quality 90) or PNG, base64-encodes the
// bytes with SIMD acceleration, and frames the payload in an OSC 1337 File=
// envelope terminated by BEL.
package iterm2

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"

	emmb64 "github.com/emmansun/base64"

	"github.com/wimpysworld/nyala/internal/render"
)

const (
	oscIntro     = "\x1b]1337;File="
	bel          = "\x07"
	emptyPayload = "\x1b]1337;File=inline=1;size=0:\x07"
	jpegQuality  = 90
)

// ImageFormat selects the image container embedded in an OSC 1337 File=
// payload.
type ImageFormat int

const (
	// FormatJPEG encodes frames as JPEG at quality 90 (the default).
	FormatJPEG ImageFormat = iota
	// FormatPNG encodes frames as lossless PNG.
	FormatPNG
)

// Renderer encodes a render.Frame as an iTerm2 OSC 1337 inline image. It owns
// no cell grid and satisfies render.Renderer for the offline and harness paths.
type Renderer struct {
	// Format selects the payload container. The zero value is FormatJPEG
	// (quality 90); FormatPNG selects lossless PNG.
	Format ImageFormat
}

// Compile-time assertion that Renderer satisfies render.Renderer.
var _ render.Renderer = (*Renderer)(nil)

// Name returns the backend identifier "iterm2".
func (*Renderer) Name() string { return "iterm2" }

// Render encodes the frame image to the configured container format,
// base64-encodes the compressed bytes, and writes one complete OSC 1337 File=
// sequence to w. A nil or zero-area image writes an empty inline sequence with
// size=0.
func (r *Renderer) Render(f render.Frame, w io.Writer) error {
	if f.Img == nil || f.Img.Bounds().Empty() {
		if _, err := io.WriteString(w, emptyPayload); err != nil {
			return fmt.Errorf("iterm2: write empty payload: %w", err)
		}
		return nil
	}

	var raw bytes.Buffer
	switch r.Format {
	case FormatJPEG:
		if err := jpeg.Encode(&raw, f.Img, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return fmt.Errorf("iterm2: encode jpeg: %w", err)
		}
	case FormatPNG:
		if err := png.Encode(&raw, f.Img); err != nil {
			return fmt.Errorf("iterm2: encode png: %w", err)
		}
	default:
		return fmt.Errorf("iterm2: unknown image format %d", r.Format)
	}

	b64 := make([]byte, emmb64.StdEncoding.EncodedLen(raw.Len()))
	emmb64.StdEncoding.Encode(b64, raw.Bytes())

	b := f.Img.Bounds()
	if _, err := fmt.Fprintf(w, "%sinline=1;width=%dpx;height=%dpx;preserveAspectRatio=0;size=%d:",
		oscIntro, b.Dx(), b.Dy(), raw.Len()); err != nil {
		return fmt.Errorf("iterm2: write OSC header: %w", err)
	}
	if _, err := w.Write(b64); err != nil {
		return fmt.Errorf("iterm2: write OSC payload: %w", err)
	}
	if _, err := io.WriteString(w, bel); err != nil {
		return fmt.Errorf("iterm2: write OSC terminator: %w", err)
	}
	return nil
}
