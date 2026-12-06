package harness

import (
	"fmt"
	"strings"

	"github.com/wimpysworld/nyala/internal/render/block"
)

// goldenArchiveComment is the leading comment stored at the top of every golden
// txtar archive. It records the format so the file reads on its own.
const goldenArchiveComment = `Nyala Stage 0 golden block grid.
One txtar file per page. The "grid" file holds the deterministic block cell grid
as one line per cell: "col,row glyph fgHex bgHex textFlag". Colours are RRGGBB
hex, textFlag is t for a text cell and b for a bitmap cell. Regenerate with
UPDATE_GOLDEN=1 go test ./internal/harness/...
`

// gridFileName is the name of the single file inside each golden archive that
// holds the encoded cell grid.
const gridFileName = "grid"

// EncodeGrid serialises a grid and its per-cell text flags to the deterministic
// golden archive bytes. flags must be nil or len Cols*Rows in row-major order;
// a nil slice classifies every cell as a bitmap cell. The output is
// byte-identical for identical inputs.
func EncodeGrid(g block.Grid, flags []bool) []byte {
	var b strings.Builder
	b.WriteString(goldenArchiveComment)
	b.WriteString("-- " + gridFileName + " --\n")
	fmt.Fprintf(&b, "cols %d rows %d\n", g.Cols, g.Rows)
	for row := range g.Rows {
		for col := range g.Cols {
			c := g.At(col, row)
			text := false
			if i := row*g.Cols + col; flags != nil && i < len(flags) {
				text = flags[i]
			}
			fmt.Fprintf(
				&b, "%d,%d U+%X %02X%02X%02X %02X%02X%02X %s\n",
				col, row,
				c.Glyph,
				c.FG.R, c.FG.G, c.FG.B,
				c.BG.R, c.BG.G, c.BG.B,
				flagField(text),
			)
		}
	}
	return []byte(b.String())
}

// CompareGolden compares the encoded grid against the committed archive at
// path. It returns ok true when they match byte for byte. When update is true
// it writes the encoded bytes to path only if they differ (write-if-changed),
// creating parent directories as needed, and reports ok true once the file
// matches. A missing file under update is treated as changed and written.
func CompareGolden(path string, g block.Grid, flags []bool, update bool) (ok bool, wrote bool, err error) {
	return compareFile(path, EncodeGrid(g, flags), update)
}

// flagField encodes the text flag as "t" for a text cell or "b" for a bitmap
// cell.
func flagField(text bool) string {
	if text {
		return "t"
	}
	return "b"
}
