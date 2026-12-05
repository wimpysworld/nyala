// Package iterm2interop decodes iTerm2 OSC 1337 inline-image terminal streams
// into an offline terminal model for compatibility tests.
package iterm2interop

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	esc          = 0x1b
	bel          = 0x07
	oscFileIntro = "1337;File="
)

var (
	pngMagic  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jpegMagic = []byte{0xff, 0xd8, 0xff}
)

// Placement records one decoded OSC 1337 inline-image command and the 1-based
// cursor position where it landed.
type Placement struct {
	Row                 int
	Col                 int
	Cols                int
	Rows                int
	Inline              bool
	PreserveAspectRatio bool
	DeclaredSize        int
	Terminator          string
	Options             map[string]string
	Format              string
	Width               int
	Height              int
	Payload             []byte
	Image               *image.RGBA
}

// Terminal holds the state left by a decoded iTerm2 terminal byte stream.
type Terminal struct {
	Placements []Placement
	// Active lists placements still on screen in draw order: a CSI 2J clear
	// removes all active placements, and a newer placement with positive cell
	// dimensions removes any earlier placement whose cell rectangle it
	// completely covers.
	Active    []Placement
	Visible   *Placement
	Clears    int
	CursorRow int
	CursorCol int
	TextRows  map[int]string
}

// Decode parses an iTerm2 terminal byte stream from an initial cursor position
// of (1, 1), tracking CSI cursor addressing and full-screen clears, printable
// UTF-8 text rows, and OSC 1337 File= inline-image placements.
func Decode(stream []byte) (*Terminal, error) {
	terminal := &Terminal{
		CursorRow: 1,
		CursorCol: 1,
		TextRows:  make(map[int]string),
	}
	rows := make(map[int][]rune)
	var activeIdx []int

	for i := 0; i < len(stream); {
		b := stream[i]
		if b == esc {
			if i+1 >= len(stream) {
				return nil, errors.New("iterm2interop: unexpected trailing ESC")
			}
			switch stream[i+1] {
			case '[':
				params, inter, final, next, err := parseCSI(stream, i)
				if err != nil {
					return nil, err
				}
				if err := applyCSI(terminal, rows, &activeIdx, params, inter, final); err != nil {
					return nil, err
				}
				i = next
			case ']':
				body, term, next, err := parseOSC(stream, i)
				if err != nil {
					return nil, err
				}
				if bytes.HasPrefix(body, []byte(oscFileIntro)) {
					placement, err := decodePlacement(body[len(oscFileIntro):], term, terminal.CursorRow, terminal.CursorCol)
					if err != nil {
						return nil, err
					}
					idx := len(terminal.Placements)
					terminal.Placements = append(terminal.Placements, placement)
					activeIdx = slices.DeleteFunc(activeIdx, func(prev int) bool {
						return coversPlacement(placement, terminal.Placements[prev])
					})
					activeIdx = append(activeIdx, idx)
					if placement.Rows > 1 {
						terminal.CursorRow += placement.Rows - 1
					}
					if placement.Cols > 0 {
						terminal.CursorCol += placement.Cols
					} else {
						terminal.CursorCol++
					}
				}
				i = next
			default:
				return nil, fmt.Errorf("iterm2interop: unexpected ESC sequence 0x%02x", stream[i+1])
			}
			continue
		}

		switch {
		case b == '\r':
			terminal.CursorCol = 1
			i++
		case b == '\n':
			terminal.CursorRow++
			i++
		case b < 0x20 || b == 0x7f:
			i++
		default:
			r, size := utf8.DecodeRune(stream[i:])
			if (r != utf8.RuneError || size > 1) && unicode.IsPrint(r) {
				cells := rows[terminal.CursorRow]
				idx := terminal.CursorCol - 1
				for len(cells) < idx {
					cells = append(cells, 0)
				}
				if idx == len(cells) {
					cells = append(cells, r)
				} else {
					cells[idx] = r
				}
				rows[terminal.CursorRow] = cells
				terminal.CursorCol++
			}
			i += size
		}
	}

	if len(activeIdx) > 0 {
		terminal.Active = make([]Placement, len(activeIdx))
		for i, idx := range activeIdx {
			terminal.Active[i] = terminal.Placements[idx]
		}
		terminal.Visible = &terminal.Placements[activeIdx[len(activeIdx)-1]]
	}
	for row, cells := range rows {
		for len(cells) > 0 && cells[len(cells)-1] == 0 {
			cells = cells[:len(cells)-1]
		}
		if len(cells) == 0 {
			continue
		}
		for i, r := range cells {
			if r == 0 {
				cells[i] = ' '
			}
		}
		terminal.TextRows[row] = string(cells)
	}
	return terminal, nil
}

func parseCSI(stream []byte, start int) (params, inter string, final byte, next int, err error) {
	j := start + 2
	paramStart := j
	for j < len(stream) && stream[j] >= 0x30 && stream[j] <= 0x3f {
		j++
	}
	paramEnd := j
	interStart := j
	for j < len(stream) && stream[j] >= 0x20 && stream[j] <= 0x2f {
		j++
	}
	interEnd := j
	if j >= len(stream) {
		return "", "", 0, 0, errors.New("iterm2interop: unterminated CSI sequence")
	}
	final = stream[j]
	if final < 0x40 || final > 0x7e {
		return "", "", 0, 0, fmt.Errorf("iterm2interop: malformed CSI byte 0x%02x", final)
	}
	return string(stream[paramStart:paramEnd]), string(stream[interStart:interEnd]), final, j + 1, nil
}

func applyCSI(terminal *Terminal, rows map[int][]rune, activeIdx *[]int, params, inter string, final byte) error {
	if inter != "" || (len(params) > 0 && params[0] >= 0x3c && params[0] <= 0x3f) {
		return nil
	}
	switch final {
	case 'H', 'f':
		row, col, err := parseCUP(params)
		if err != nil {
			return err
		}
		terminal.CursorRow = row
		terminal.CursorCol = col
	case 'J':
		if params == "2" {
			terminal.Clears++
			*activeIdx = (*activeIdx)[:0]
			clear(rows)
		}
	}
	return nil
}

func coversPlacement(newer, older Placement) bool {
	if newer.Cols <= 0 || newer.Rows <= 0 || older.Cols <= 0 || older.Rows <= 0 {
		return false
	}
	return newer.Row <= older.Row &&
		newer.Col <= older.Col &&
		newer.Row+newer.Rows >= older.Row+older.Rows &&
		newer.Col+newer.Cols >= older.Col+older.Cols
}

func parseCUP(params string) (row, col int, err error) {
	if params == "" {
		return 1, 1, nil
	}
	rowStr, colStr, hasSep := strings.Cut(params, ";")
	if hasSep && strings.Contains(colStr, ";") {
		return 0, 0, fmt.Errorf("iterm2interop: malformed CUP parameters %q", params)
	}
	row, ok := parseCUPCoord(rowStr)
	if !ok {
		return 0, 0, fmt.Errorf("iterm2interop: invalid CUP row %q", rowStr)
	}
	col, ok = parseCUPCoord(colStr)
	if !ok {
		return 0, 0, fmt.Errorf("iterm2interop: invalid CUP column %q", colStr)
	}
	return row, col, nil
}

func parseCUPCoord(s string) (int, bool) {
	if s == "" {
		return 1, true
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	if n == 0 {
		return 1, true
	}
	return n, true
}

func parseOSC(stream []byte, start int) (body []byte, term string, next int, err error) {
	for j := start + 2; j < len(stream); j++ {
		switch stream[j] {
		case bel:
			return stream[start+2 : j], "\x07", j + 1, nil
		case esc:
			if j+1 < len(stream) && stream[j+1] == '\\' {
				return stream[start+2 : j], "\x1b\\", j + 2, nil
			}
			return nil, "", 0, errors.New("iterm2interop: unexpected ESC inside OSC sequence")
		}
	}
	return nil, "", 0, errors.New("iterm2interop: unterminated OSC sequence")
}

func decodePlacement(body []byte, term string, row, col int) (Placement, error) {
	paramBytes, payloadBytes, ok := bytes.Cut(body, []byte{':'})
	if !ok {
		return Placement{}, errors.New("iterm2interop: OSC 1337 File sequence lacks ':' separator")
	}
	options, err := parseOptions(string(paramBytes))
	if err != nil {
		return Placement{}, err
	}
	if options["inline"] != "1" {
		return Placement{}, fmt.Errorf("iterm2interop: inline placement requires inline=1, got %q", options["inline"])
	}

	declaredSize := -1
	if sizeStr, ok := options["size"]; ok {
		n, err := strconv.Atoi(sizeStr)
		if err != nil || n < 0 {
			return Placement{}, fmt.Errorf("iterm2interop: invalid size=%q", sizeStr)
		}
		declaredSize = n
	}

	if bytes.ContainsAny(payloadBytes, "\r\n") {
		return Placement{}, errors.New("iterm2interop: base64 payload contains line breaks")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(string(payloadBytes))
	if err != nil {
		return Placement{}, fmt.Errorf("iterm2interop: decode base64 payload: %w", err)
	}
	if len(raw) == 0 {
		return Placement{}, errors.New("iterm2interop: empty image payload")
	}
	if declaredSize >= 0 && len(raw) != declaredSize {
		return Placement{}, fmt.Errorf("iterm2interop: declared size=%d does not match decoded payload length %d", declaredSize, len(raw))
	}

	format, rgba, err := decodeImage(raw)
	if err != nil {
		return Placement{}, err
	}
	return Placement{
		Row:                 row,
		Col:                 col,
		Cols:                parseCellCount(options["width"]),
		Rows:                parseCellCount(options["height"]),
		Inline:              true,
		PreserveAspectRatio: options["preserveAspectRatio"] != "0",
		DeclaredSize:        declaredSize,
		Terminator:          term,
		Options:             options,
		Format:              format,
		Width:               rgba.Bounds().Dx(),
		Height:              rgba.Bounds().Dy(),
		Payload:             raw,
		Image:               rgba,
	}, nil
}

func parseOptions(raw string) (map[string]string, error) {
	options := make(map[string]string)
	for field := range strings.SplitSeq(raw, ";") {
		if field == "" {
			return nil, errors.New("iterm2interop: empty parameter field")
		}
		key, value, ok := strings.Cut(field, "=")
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("iterm2interop: malformed parameter field %q", field)
		}
		if _, exists := options[key]; exists {
			return nil, fmt.Errorf("iterm2interop: duplicate parameter key %q", key)
		}
		options[key] = value
	}
	return options, nil
}

func parseCellCount(value string) int {
	if value == "" {
		return 0
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func decodeImage(raw []byte) (string, *image.RGBA, error) {
	switch {
	case bytes.HasPrefix(raw, pngMagic):
		decoded, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return "", nil, fmt.Errorf("iterm2interop: decode PNG: %w", err)
		}
		return "png", toRGBA(decoded), nil
	case bytes.HasPrefix(raw, jpegMagic):
		decoded, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return "", nil, fmt.Errorf("iterm2interop: decode JPEG: %w", err)
		}
		return "jpeg", toRGBA(decoded), nil
	default:
		return "", nil, errors.New("iterm2interop: unsupported image format")
	}
}

func toRGBA(src image.Image) *image.RGBA {
	bounds := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(out, out.Bounds(), src, bounds.Min, draw.Src)
	return out
}
