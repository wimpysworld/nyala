package iterm2

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/wimpysworld/nyala/internal/renderdecode"
)

func encodedTestJPEG(t *testing.T, img image.Image) (b64 string, rawLen int) {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		t.Fatalf("encode test JPEG: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), buf.Len()
}

func encodedTestPNG(t *testing.T, img image.Image) (b64 string, rawLen int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test PNG: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), buf.Len()
}

func largeTestImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	var state uint32 = 1
	for i := 0; i < len(img.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		binary.LittleEndian.PutUint32(img.Pix[i:i+4], state)
		img.Pix[i+3] = 0xff
	}
	return img
}

// TestLiveEncoderEncodeDirectWireAndReuse checks that EncodeDirect wraps valid
// base64 JPEG and PNG payloads verbatim with cell dimensions and
// preserveAspectRatio=0 (omitting all three when cols or rows is non-positive),
// exact size=<n>, clean DecodeITerm2 round-trip, and assembly buffer reuse
// across consecutive frames.
func TestLiveEncoderEncodeDirectWireAndReuse(t *testing.T) {
	src := knownFrame(t).Img
	jpegB64, jpegLen := encodedTestJPEG(t, src)
	pngB64, pngLen := encodedTestPNG(t, src)

	// Multi-chunk (>64 KiB base64) payload exercises chunked strict validation.
	largePNG, largePNGLen := encodedTestPNG(t, largeTestImage())
	if len(largePNG) <= validationSize {
		t.Fatalf("large PNG base64 length = %d, want > %d", len(largePNG), validationSize)
	}

	cases := []struct {
		name       string
		payload    string
		rawLen     int
		cols, rows int
		wantParams string
		wantBounds image.Rectangle
	}{
		{
			name:       "jpeg with cell size",
			payload:    jpegB64,
			rawLen:     jpegLen,
			cols:       80,
			rows:       23,
			wantParams: fmt.Sprintf("inline=1;width=80;height=23;preserveAspectRatio=0;size=%d", jpegLen),
			wantBounds: src.Bounds(),
		},
		{
			name:       "png with cell size",
			payload:    pngB64,
			rawLen:     pngLen,
			cols:       120,
			rows:       40,
			wantParams: fmt.Sprintf("inline=1;width=120;height=40;preserveAspectRatio=0;size=%d", pngLen),
			wantBounds: src.Bounds(),
		},
		{
			name:       "non-positive cols omits dimensions",
			payload:    jpegB64,
			rawLen:     jpegLen,
			cols:       0,
			rows:       23,
			wantParams: fmt.Sprintf("inline=1;size=%d", jpegLen),
			wantBounds: src.Bounds(),
		},
		{
			name:       "non-positive rows omits dimensions",
			payload:    pngB64,
			rawLen:     pngLen,
			cols:       80,
			rows:       -1,
			wantParams: fmt.Sprintf("inline=1;size=%d", pngLen),
			wantBounds: src.Bounds(),
		},
		{
			name:       "multi-chunk png",
			payload:    largePNG,
			rawLen:     largePNGLen,
			cols:       100,
			rows:       30,
			wantParams: fmt.Sprintf("inline=1;width=100;height=30;preserveAspectRatio=0;size=%d", largePNGLen),
			wantBounds: image.Rect(0, 0, 256, 256),
		},
	}

	var enc LiveEncoder
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := enc.EncodeDirect(&out, tc.payload, tc.cols, tc.rows); err != nil {
				t.Fatalf("EncodeDirect() = %v", err)
			}
			wire := out.String()
			if !strings.HasPrefix(wire, oscIntro) {
				t.Fatalf("wire missing OSC 1337 prefix: %q", wire[:min(len(wire), 24)])
			}
			if !strings.HasSuffix(wire, bel) {
				t.Fatal("wire missing BEL terminator")
			}
			inner := strings.TrimSuffix(strings.TrimPrefix(wire, oscIntro), bel)
			params, body, ok := strings.Cut(inner, ":")
			if !ok {
				t.Fatal("wire missing ':' separator")
			}
			if params != tc.wantParams {
				t.Fatalf("params = %q, want %q", params, tc.wantParams)
			}
			if body != tc.payload {
				t.Fatal("payload was altered instead of passed through verbatim")
			}

			decoded, err := renderdecode.DecodeITerm2(out.Bytes())
			if err != nil {
				t.Fatalf("DecodeITerm2() = %v", err)
			}
			if !decoded.Bounds().Eq(tc.wantBounds) {
				t.Fatalf("decoded bounds = %v, want %v", decoded.Bounds(), tc.wantBounds)
			}
		})
	}

	// Verify consecutive frames reuse the assembly buffer without aliasing prior output.
	var first, second bytes.Buffer
	if err := enc.EncodeDirect(&first, jpegB64, 80, 23); err != nil {
		t.Fatalf("first EncodeDirect() = %v", err)
	}
	firstCap := cap(enc.frame)
	firstPtr := &enc.frame[:1][0]
	firstCopy := bytes.Clone(first.Bytes())

	if err := enc.EncodeDirect(&second, pngB64, 40, 12); err != nil {
		t.Fatalf("second EncodeDirect() = %v", err)
	}
	if cap(enc.frame) != firstCap || &enc.frame[:1][0] != firstPtr {
		t.Fatal("EncodeDirect reallocated assembly buffer for smaller consecutive frame")
	}
	if !bytes.Equal(first.Bytes(), firstCopy) {
		t.Fatal("second frame mutated first frame output")
	}
}

// TestLiveEncoderEncodeDirectZeroAllocs ensures steady-state framing allocates
// nothing on the live hot path for both JPEG and PNG payloads.
func TestLiveEncoderEncodeDirectZeroAllocs(t *testing.T) {
	src := knownFrame(t).Img
	jpegB64, _ := encodedTestJPEG(t, src)
	pngB64, _ := encodedTestPNG(t, src)

	for _, tc := range []struct {
		name    string
		payload string
	}{
		{name: "jpeg", payload: jpegB64},
		{name: "png", payload: pngB64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var enc LiveEncoder
			// Warm the assembly buffer and validation scratch pool.
			if err := enc.EncodeDirect(io.Discard, tc.payload, 80, 23); err != nil {
				t.Fatalf("warm-up EncodeDirect() = %v", err)
			}
			allocs := testing.AllocsPerRun(50, func() {
				if err := enc.EncodeDirect(io.Discard, tc.payload, 80, 23); err != nil {
					t.Fatalf("EncodeDirect() = %v", err)
				}
			})
			if allocs != 0 {
				t.Fatalf("steady-state EncodeDirect(%s) allocs = %v, want 0", tc.name, allocs)
			}
		})
	}
}

// TestLiveEncoderRejectsInvalidBeforeWrite checks that EncodeDirect and
// ValidDirectJPEGData reject empty payloads, non-strict base64, embedded
// control bytes (BEL/ESC/newline), wrong magic, and truncated JPEG/PNG
// payloads before writing any bytes to w.
func TestLiveEncoderRejectsInvalidBeforeWrite(t *testing.T) {
	src := knownFrame(t).Img
	validJPEG, _ := encodedTestJPEG(t, src)
	validPNG, _ := encodedTestPNG(t, src)

	rawJPEG, err := base64.StdEncoding.DecodeString(validJPEG)
	if err != nil {
		t.Fatalf("decode test JPEG: %v", err)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(validPNG)
	if err != nil {
		t.Fatalf("decode test PNG: %v", err)
	}

	// Craft non-strict base64: a 7-byte JPEG prefix+EOI encodes with trailing
	// padding whose unused low bits must be zero. Flipping an unused bit yields
	// non-strict base64 that Strict() must reject.
	nonStrictJPEG := base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0xff, 0xd9})
	nonStrictBytes := []byte(nonStrictJPEG)
	nonStrictBytes[len(nonStrictBytes)-3] ^= 1
	nonStrictJPEG = string(nonStrictBytes)

	cases := map[string]string{
		"empty":                 "",
		"bad length":            validJPEG + "A",
		"non-strict padding":    nonStrictJPEG,
		"embedded BEL":          validJPEG[:8] + "\x07" + validJPEG[9:],
		"embedded ESC":          validJPEG[:8] + "\x1b" + validJPEG[9:],
		"embedded newlines":     validJPEG[:8] + "\n\n\n\n" + validJPEG[8:],
		"interior padding":      validJPEG[:8] + "=" + validJPEG[9:],
		"non-image magic":       base64.StdEncoding.EncodeToString([]byte("GIF89a000000")),
		"truncated SOI":         base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0x00, 0x00, 0xff, 0xd9}),
		"overlapping SOI EOI":   base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0xff, 0xd9}),
		"truncated JPEG no EOI": base64.StdEncoding.EncodeToString(rawJPEG[:len(rawJPEG)-2]),
		"truncated PNG no IEND": base64.StdEncoding.EncodeToString(rawPNG[:len(rawPNG)-12]),
		"short PNG under 57B":   base64.StdEncoding.EncodeToString(append(append([]byte(nil), pngMagic[:]...), pngIEND[:]...)),
		"non-base64 in PNG":     validPNG[:12] + "\x07" + validPNG[13:],
	}

	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			if ValidDirectJPEGData(payload) {
				t.Fatalf("ValidDirectJPEGData(%q) = true, want false", name)
			}
			var enc LiveEncoder
			var out bytes.Buffer
			err := enc.EncodeDirect(&out, payload, 80, 23)
			if !errors.Is(err, ErrInvalidImageData) {
				t.Fatalf("EncodeDirect(%q) error = %v, want ErrInvalidImageData", name, err)
			}
			if out.Len() != 0 {
				t.Fatalf("EncodeDirect(%q) wrote %d bytes before rejecting, want 0", name, out.Len())
			}
		})
	}

	// ValidDirectJPEGData accepts valid JPEG and rejects valid PNG.
	if !ValidDirectJPEGData(validJPEG) {
		t.Fatal("ValidDirectJPEGData(validJPEG) = false, want true")
	}
	if ValidDirectJPEGData(validPNG) {
		t.Fatal("ValidDirectJPEGData(validPNG) = true, want false")
	}
}
