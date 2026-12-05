package iterm2

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/wimpysworld/nyala/internal/render"
)

func knownFrame(t *testing.T) render.Frame {
	t.Helper()
	const w, h = 8, 12
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	red := color.RGBA{R: 0xff, G: 0x00, B: 0x00, A: 0xff}
	blue := color.RGBA{R: 0x00, G: 0x00, B: 0xff, A: 0xff}
	for y := range h {
		for x := range w {
			if y < h/2 {
				img.SetRGBA(x, y, red)
			} else {
				img.SetRGBA(x, y, blue)
			}
		}
	}
	return render.Frame{Img: img}
}

func TestRenderWireContract(t *testing.T) {
	cases := []struct {
		name     string
		renderer Renderer
		magic    []byte
	}{
		{name: "jpeg default", renderer: Renderer{}, magic: []byte{0xff, 0xd8, 0xff}},
		{name: "png", renderer: Renderer{Format: FormatPNG}, magic: []byte("\x89PNG\r\n\x1a\n")},
	}

	f := knownFrame(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.renderer
			if got := r.Name(); got != "iterm2" {
				t.Fatalf("Name() = %q, want %q", got, "iterm2")
			}

			var buf bytes.Buffer
			if err := r.Render(f, &buf); err != nil {
				t.Fatalf("Render() = %v", err)
			}
			out := buf.String()
			if !strings.HasPrefix(out, "\x1b]1337;File=") {
				t.Fatalf("payload missing OSC 1337 prefix: %q", out[:min(len(out), 24)])
			}
			if !strings.HasSuffix(out, "\x07") {
				t.Fatal("payload missing BEL terminator")
			}

			inner := strings.TrimSuffix(strings.TrimPrefix(out, "\x1b]1337;File="), "\x07")
			params, b64, ok := strings.Cut(inner, ":")
			if !ok {
				t.Fatalf("payload missing ':' separator: %q", inner[:min(len(inner), 64)])
			}

			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				t.Fatalf("base64 decode: %v", err)
			}
			if !bytes.HasPrefix(raw, tc.magic) {
				t.Fatalf("decoded image magic = %x, want prefix %x", raw[:min(len(raw), len(tc.magic))], tc.magic)
			}

			wantParams := fmt.Sprintf("inline=1;width=8px;height=12px;preserveAspectRatio=0;size=%d", len(raw))
			if params != wantParams {
				t.Fatalf("params = %q, want %q", params, wantParams)
			}
		})
	}
}

func TestRenderEmptyImage(t *testing.T) {
	cases := []struct {
		name string
		f    render.Frame
	}{
		{name: "nil image", f: render.Frame{}},
		{name: "zero-area image", f: render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 0, 0))}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r Renderer
			var buf bytes.Buffer
			if err := r.Render(tc.f, &buf); err != nil {
				t.Fatalf("Render() = %v", err)
			}
			const want = "\x1b]1337;File=inline=1;size=0:\x07"
			if got := buf.String(); got != want {
				t.Fatalf("empty payload = %q, want %q", got, want)
			}
		})
	}
}

func TestRenderUnknownFormat(t *testing.T) {
	r := Renderer{Format: ImageFormat(99)}
	var buf bytes.Buffer
	if err := r.Render(knownFrame(t), &buf); err == nil {
		t.Fatal("Render() succeeded for unknown ImageFormat, want error")
	}
}
