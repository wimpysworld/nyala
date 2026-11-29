# Terminal Compatibility

Nyala detects terminal capabilities at startup and selects the highest-fidelity backend that the terminal supports: Kitty, then Sixel, then Block. See [Block and Colour Modes](Block-and-Colour-Modes) for Block glyph schemes, colour modes, and OSC 4 palette behaviour.

## Terminals

Block shows the glyph mode that Nyala auto-selects; `--blocks` overrides it. Yes under Sixel or Kitty means the protocol works in that terminal. No can also mean that Nyala disables a protocol to avoid a terminal-side limit. Terminals disagree on the cell-pixel units they report, but Nyala normalises layout density, so every terminal lays out the same page at the same text size.

| Terminal | Block | Sixel | Kitty | Notes |
| --- | --- | --- | --- | --- |
| Alacritty | Sextant | Yes | No | Sixel works in the tested environment; stock upstream differs. Built-in sextants can show a one-pixel seam. |
| Contour | Sextant | Yes | Yes | Kitty graphics need Contour 0.7 or newer. |
| Foot | Sextant | Yes | No | |
| Ghostty | Sextant | No | Yes | No Sixel support. |
| Kitty | Sextant | No | Yes | Native protocol. Shared-memory fast path where available, direct PNG fallback. |
| mlterm | Quadrant | Yes | No | High-cardinality Block colours can be sparse in the compact-truecolour build; use `--color=256`. |
| Rio | Sextant | No | Yes | See the Rio 0.4.x note below. |
| WezTerm | Sextant | Yes | Yes | Sixel is documented as preliminary. |

Sixel frame rates vary widely across terminals because the emulator parser sets the rate rather than Nyala. In a 2560x1600 run, Nyala's own cost held constant (decode 13.0 to 13.7 ms, encode 28.3 to 30.3 ms) while delivered frames ranged 13x: mlterm 22.9 fps, Alacritty 17.5, foot 8.1, Contour 4.0, WezTerm 1.8. See [Benchmarks and Comparison](Benchmarks-and-Comparison) and [Evolution](Evolution) for the full measurement record.

> [!NOTE]
> **Rio 0.4.x.** Rio advertises Sixel but does not render it, so Nyala excludes Sixel from auto backend selection. Rio's style table caps truecolour, so auto colour uses the xterm-256 palette. `--color=256` and `--color=grey` remain available. `--color=truecolor` is rejected. Kitty graphics work, with the live fps badge omitted.

## Multiplexers

Block works in every multiplexer below. Its glyph mode follows the outer terminal. Nyala uses Block when it cannot verify graphics support.

| Multiplexer | Block | Sixel | Kitty | Notes |
| --- | --- | --- | --- | --- |
| tmux | Host mode | Automatic when verified | Experimental opt-in | Sixel needs tmux 3.6+ built with `--enable-sixel` (3.6b+ recommended) and Sixel support on every client that can view the pane. |
| zellij | Host mode | No | No | Sixel blocked by upstream zellij defects. |
| GNU screen | Host mode | No | No | No graphics passthrough. |
| Herdr | Host mode | No | Direct PNG when verified | Nyala needs a positive Kitty graphics reply and valid cell pixel geometry. |

Nyala reads tmux settings without changing them. The graphics checks run at startup. Restart Nyala after reattaching or changing clients.

### Experimental Kitty graphics in tmux

Prefer native Sixel when Nyala detects it, or use Block. To try Kitty passthrough on tmux 3.6 or later, use an outer terminal that supports Kitty Unicode placeholders. The opt-in is for passthrough, including on tmux 3.8, not native Kitty graphics in development versions of tmux.

Run these commands inside the intended pane:

```sh
tmux set-option -p -t "$TMUX_PANE" allow-passthrough on
NYALA_TMUX_KITTY=1 nyala --backend kitty
```

`NYALA_TMUX_KITTY=1` tells Nyala that the outer terminal supports Kitty Unicode placeholders. Nyala checks that it runs in the target pane, with valid cell pixel geometry and one attached client that can view the pane. That client needs UTF-8 and truecolour. The pane must have `allow-passthrough on`, not `all`, and the server must have an `input-buffer-size` of at least 8192 bytes. The Kitty transport uses direct PNG, not shared memory.

Nested tmux and concurrent Kitty graphics applications are outside this experimental setup. If a check fails, `--backend kitty` reports that Kitty is unavailable. Omit `--backend kitty` to let Nyala choose native Sixel or Block.

The Kitty page area can use up to 297 columns and 297 rows. If the pane is larger, increase the terminal font size, use a smaller pane, or start Nyala with `--backend block`.

## Observed compatibility evidence

Terminal support is a recorded fact, never an inference. Unicode assignment, font coverage, and another scheme's allow-list are not proof that one terminal draws a glyph set at one-cell width with clean alignment. A support claim needs the terminal, its version, the font path, any multiplexer path, and the rendering mode it was observed under.

### Sextant scheme

The sextant allow-list lives in [`internal/viewer/sextant.go`](https://github.com/wimpysworld/nyala/blob/main/internal/viewer/sextant.go). It proves only the U+1FB00..U+1FB3B sextant range on the listed terminals. It is not evidence for any other glyph range.

### Quadrant scheme

The quadrant scheme draws the U+2596..U+259F quadrant glyphs, the half blocks U+2580, U+2584, U+258C, U+2590, and the full block U+2588.

| Terminal | Version | Font path | Multiplexer | Mode | Result |
| --- | --- | --- | --- | --- | --- |
| KMSCON | unrecorded | default | none | Quadrant scheme | Renders correctly; owner-tested 2026-09-02 |

### OSC 4 palette support

See [Block and Colour Modes](Block-and-Colour-Modes) for the OSC 4 probe, adaptive palette policy, write-pressure fallback, bare `OSC 104` restore, and multiplexer and Linux console limits.

| Terminal | Version | Font path | Multiplexer | Mode | Result |
| --- | --- | --- | --- | --- | --- |

The table is empty because no terminal is recorded yet. The table records evidence for a behaviour that ships, not a gate on it.
