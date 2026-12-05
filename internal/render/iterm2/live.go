package iterm2

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	emmb64 "github.com/emmansun/base64"
)

// ErrInvalidImageData reports that a direct iTerm2 payload is not a valid
// strict base64 JPEG or PNG image suitable for verbatim OSC 1337 framing.
var ErrInvalidImageData = errors.New("iterm2: invalid base64 image payload")

const (
	base64JPEGPrefix = "/9j/"
	base64PNGPrefix  = "iVBORw0KGgo"
	validationSize   = 64 * 1024
	minJPEGBytes     = 5  // 3-byte SOI+marker prefix plus non-overlapping 2-byte EOI
	minPNGBytes      = 57 // 8-byte signature plus IHDR, IDAT, and IEND framing
)

var (
	jpegMagic         = [...]byte{0xff, 0xd8, 0xff}
	jpegEOI           = [...]byte{0xff, 0xd9}
	pngMagic          = [...]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	pngIEND           = [...]byte{0x00, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}
	strictBase64      = emmb64.StdEncoding.Strict()
	validationScratch = sync.Pool{New: func() any { return new([validationSize / 4 * 3]byte) }}
)

// ValidDirectJPEGData reports whether data is strict standard base64 whose
// decoded bytes begin with the three-byte JPEG start-of-image marker prefix
// (0xFF 0xD8 0xFF) and end with the two-byte JPEG end-of-image marker
// (0xFF 0xD9). It validates bounded chunks with pooled scratch and SIMD base64
// decoding, without materialising or pixel-decoding the image.
func ValidDirectJPEGData(data string) bool {
	if !strings.HasPrefix(data, base64JPEGPrefix) {
		return false
	}
	_, ok := validateDirectPayload(data, jpegMagic[:], jpegEOI[:], minJPEGBytes)
	return ok
}

// decodedBase64Len returns the decoded byte length of a non-empty standard
// base64 string whose length is a multiple of four.
func decodedBase64Len(data string) int {
	n := len(data) / 4 * 3
	if data[len(data)-1] == '=' {
		n--
		if data[len(data)-2] == '=' {
			n--
		}
	}
	return n
}

// validateDirectPayload checks that data is strict standard base64 with no
// ignored whitespace or control bytes, that its decoded length is at least
// minBytes, that its decoded bytes start with magic, and that its decoded bytes
// end with trailer. It returns the exact decoded byte length on success.
func validateDirectPayload(data string, magic, trailer []byte, minBytes int) (int, bool) {
	if len(data) == 0 || len(data)%4 != 0 {
		return 0, false
	}
	expected := decodedBase64Len(data)
	if expected < minBytes {
		return 0, false
	}

	// The decoder only reads src. This zero-copy view avoids allocating a
	// second encoded frame while the bounded scratch receives each chunk.
	src := unsafe.Slice(unsafe.StringData(data), len(data))
	scratch := validationScratch.Get().(*[validationSize / 4 * 3]byte)
	defer validationScratch.Put(scratch)

	var tail [len(pngIEND)]byte
	tailN := 0
	wantTail := len(trailer)

	first := true
	total := 0
	for len(src) > 0 {
		nsrc := min(len(src), validationSize)
		if nsrc < len(src) && (src[nsrc-1] == '=' || src[nsrc-2] == '=') {
			return 0, false
		}
		n, err := strictBase64.Decode(scratch[:], src[:nsrc])
		if err != nil {
			return 0, false
		}
		// Reject any chunk where ignored whitespace (\r or \n) shortened the
		// decoded output relative to the chunk's base64 byte count.
		if nsrc < len(src) && n != nsrc/4*3 {
			return 0, false
		}
		chunk := scratch[:n]
		if first {
			if len(chunk) < len(magic) || !bytes.HasPrefix(chunk, magic) {
				return 0, false
			}
			first = false
		}
		switch {
		case len(chunk) >= wantTail:
			copy(tail[:wantTail], chunk[len(chunk)-wantTail:])
			tailN = wantTail
		case tailN+len(chunk) <= wantTail:
			copy(tail[tailN:], chunk)
			tailN += len(chunk)
		default:
			keep := wantTail - len(chunk)
			copy(tail[:keep], tail[tailN-keep:tailN])
			copy(tail[keep:wantTail], chunk)
			tailN = wantTail
		}
		total += n
		src = src[nsrc:]
	}
	if total != expected || tailN != wantTail || !bytes.Equal(tail[:wantTail], trailer) {
		return 0, false
	}
	return expected, true
}

// LiveEncoder frames direct base64 JPEG or PNG payloads into iTerm2 OSC 1337
// File= sequences while reusing its assembly buffer across live frames. It is
// not safe for concurrent use; the viewer drives it from one goroutine.
type LiveEncoder struct {
	frame []byte // reused OSC 1337 frame assembly buffer
}

// EncodeDirect wraps an already-encoded base64 JPEG or PNG payload verbatim in
// an OSC 1337 File= sequence with no image decode or re-encode. A positive cols
// and rows pair adds cell-sized width, height, and preserveAspectRatio=0
// parameters so the terminal stretches the image to that exact grid area; a
// non-positive pair omits all three. A malformed or unsupported payload returns
// ErrInvalidImageData before writing any bytes to w.
func (e *LiveEncoder) EncodeDirect(w io.Writer, payload string, cols, rows int) error {
	var (
		size int
		ok   bool
	)
	switch {
	case strings.HasPrefix(payload, base64JPEGPrefix):
		size, ok = validateDirectPayload(payload, jpegMagic[:], jpegEOI[:], minJPEGBytes)
	case strings.HasPrefix(payload, base64PNGPrefix):
		size, ok = validateDirectPayload(payload, pngMagic[:], pngIEND[:], minPNGBytes)
	}
	if !ok {
		return ErrInvalidImageData
	}

	const maxHeaderLen = 96
	if need := maxHeaderLen + len(payload) + len(bel); cap(e.frame) < need {
		e.frame = make([]byte, 0, need)
	}
	e.frame = e.frame[:0]
	e.frame = append(e.frame, oscIntro...)
	e.frame = append(e.frame, "inline=1"...)
	if cols > 0 && rows > 0 {
		e.frame = append(e.frame, ";width="...)
		e.frame = strconv.AppendInt(e.frame, int64(cols), 10)
		e.frame = append(e.frame, ";height="...)
		e.frame = strconv.AppendInt(e.frame, int64(rows), 10)
		e.frame = append(e.frame, ";preserveAspectRatio=0"...)
	}
	e.frame = append(e.frame, ";size="...)
	e.frame = strconv.AppendInt(e.frame, int64(size), 10)
	e.frame = append(e.frame, ':')
	e.frame = append(e.frame, payload...)
	e.frame = append(e.frame, bel...)

	if _, err := w.Write(e.frame); err != nil {
		return fmt.Errorf("iterm2: write OSC payload: %w", err)
	}
	return nil
}
