# Block and Colour Modes

Nyala supports two glyph schemes and three colour modes for the Block backend. See [Terminal Compatibility](Terminal-Compatibility) for per-terminal auto-selection and observed evidence, and [`docs/ARCHITECTURE.md`](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md) for design rationale.

## Block glyph schemes

The `--blocks` flag accepts `auto`, `sextant`, or `quadrant`.

| Scheme | Flag value | Source pixels per cell | Selection |
| --- | --- | --- | --- |
| Quadrant | `quadrant` | 2x4, reduced to a 2x2 mask | Explicit choice and fallback |
| Sextant | `sextant` | 2x3 | Used when the sextant check passes, otherwise Quadrant |

`auto` picks Sextant on terminals known to self-draw it, read from a static allow-list of environment variables, and Quadrant elsewhere. The interactive Block-mode cycle (<kbd>Alt</kbd>+<kbd>B</kbd> and <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>B</kbd>) contains Quadrant and Sextant. An experimental Shaded scheme existed and was rejected on A/B evidence, recorded in [`docs/ARCHITECTURE.md`](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md).

## Colour modes

The `--color` flag accepts `auto`, `truecolor`, `256`, or `grey`. These modes affect only the Block backend. Kitty, iTerm2, and Sixel ignore the colour mode.

Colour mode precedence is an explicit non-`auto` `--color` value, then `NO_COLOR` for `auto`, then detection. Detection treats `COLORTERM=kmscon`, `COLORTERM=truecolor`, or `COLORTERM=24bit` as `truecolor`, even without a TTY. Every other profile, TTY or not, starts in `256`, the floor mode that every remaining colour mode builds on because every modern terminal renders indexed colour. On a real TTY, the stored capability for the colour cycle is floored at `256`. A non-TTY keeps its detected capability. A permitted explicit value selects that exact starting mode.

| Mode | Block output | `auto` selection |
| --- | --- | --- |
| `truecolor` | Exact 24-bit foreground and background colours | A truecolour profile or recognised truecolour `COLORTERM` value |
| `256` | Adaptive scene-fitted 240-entry palette at indexes 16..255 by default when terminal palette control is available, otherwise canonical xterm palette at indexes 16..255 | Every profile below truecolour |
| `grey` | Adaptive scene-fitted greyscale ramp at indexes 16..255 by default when terminal palette control is available, otherwise fixed xterm greyscale ramp at indexes 232..255 | `NO_COLOR` |

Static `256` maps each RGB colour to the CIEDE2000-nearest canonical xterm entry in indexes 16..255. `grey` quantises by luma only: it maps the Rec.601 key `77R + 150G + 29B` to the nearest grey in its active ramp. On the fixed xterm ramp in indexes 232..255, the reference levels are 8, 18, through 238 in steps of 10, and an exact midpoint selects the lighter grey.

### Interactive cycling and automatic fallback

<kbd>Alt</kbd>+<kbd>C</kbd> cycles `truecolor` -> `256` -> `grey`, then wraps. A left-click on the bottom bar's colour badge does the same, and a right-click cycles backwards like <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd>. The cycle skips modes above the effective terminal capability. An explicit mode asserts support for that mode and can raise a lower detected capability, but terminal safety restrictions remain hard caps. `NO_COLOR` changes the automatic starting mode only and does not lower the detected capability for the cycle.

When `--color=auto` starts Block in `truecolor`, Nyala can fall back to adaptive `256` while Block is active after sustained terminal write pressure. Sustained terminal write pressure triggers this change, not the terminal name. The automatic change requires a successful OSC 4 probe and the adaptive palette policy. Nyala does not promote the mode back to `truecolor` automatically. When fallback triggers, the bottom bar badge reads `240a`, and About reads `240 Adaptive`.

An explicit `--color=truecolor` prevents the automatic fallback and keeps `truecolor` until the user changes it. Every colour flag still permits <kbd>Alt</kbd>+<kbd>C</kbd> and <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd>. With `--color=auto`, a manual cycle back to `truecolor` resets the pressure detector and permits another automatic fallback.

## Adaptive and static palettes (OSC 4)

The default palette policy is adaptive. The `256` and `grey` modes use adaptive palettes when terminal palette control is available. Press <kbd>Alt</kbd>+<kbd>P</kbd> to switch between adaptive and static palettes for the current Nyala process. The static policy acts as a session fallback for comparing the two outputs or using a terminal path where palette updates are slow.

<kbd>Alt</kbd>+<kbd>P</kbd> works only while Block is active in `256` or `grey` mode and the startup probe confirmed palette control. It does nothing without palette control, under another backend, or in `truecolor` mode. Active navigation-bar modes do not change these gates: registered Alt render bindings work in chrome, URL edit, find, menu, and About modes, and repaint the active row. The selection stays set across <kbd>Alt</kbd>+<kbd>C</kbd>, <kbd>Alt</kbd>+<kbd>B</kbd>, <kbd>Alt</kbd>+<kbd>R</kbd>, reloads, and resizes. A new Nyala process starts adaptive again.

### Startup probe and OSC 4 updates

Nyala confirms palette control with the startup `OSC 4 ; 16 ; ?` probe. Support is the probe's verdict, never a `TERM` heuristic. A `TERM` value, a terminfo entry, and another terminal's behaviour are not proof that a terminal accepts a written palette and restores it.

On a terminal that did not answer the probe, `256` keeps the canonical xterm palette and `grey` keeps the fixed xterm greyscale ramp. The navigation and About badges report these effective static paths, and <kbd>Alt</kbd>+<kbd>P</kbd> does nothing.

On a terminal that answered, adaptive `256` quantises each Block frame to a 240-entry palette fitted to that frame, and adaptive `grey` fits a greyscale ramp to the page. Both modes write the scene-fitted entries into indexes 16..255 and leave indexes 0..15 on the user's theme.

A palette change writes the palette as a series of short OSC 4 sequences of at most seven entries each, paired with a full repaint, so the cells and the palette always describe the same frame. The sequences stay short because terminal parsers cap the number of OSC parameters they accept: Alacritty and Rio stop at sixteen and drop an oversized sequence entirely, so a single batched write sets no register at all on those terminals. A frame that reuses the palette writes no palette bytes. A completed re-fit also writes no palette bytes when its active length, emitted entries, and complete LUT are unchanged.

### Scene-fitted greyscale ramp

The scene-fitted greyscale ramp holds every luma level that the page uses when the page uses 240 or fewer. Above 240 levels, the fit merges the closest-populated neighbours down to 240 entries. A frame reuses the ramp while the mean squared luma error stays within the reuse threshold, so small changes write no palette bytes. On a re-fit, a register that moves by two luma levels or fewer keeps its old value, which damps flicker. On the browser-free harness, the fitted ramp scores higher structural similarity and lower colour error than the fixed ramp on greyscale, text, and dark gradient pages, at a small extra compose cost per frame with no allocations.

### Palette restoration and environment limits

> [!NOTE]
> The `256` and `grey` outputs use only indexes 16..255, which terminals do not customarily redefine. In adaptive mode, Nyala redefines those indexes and writes bare `OSC 104` to restore the terminal palette when <kbd>Alt</kbd>+<kbd>P</kbd> selects static, on exit, on every backend switch, and on a colour cycle to another mode (including a cycle between `256` and `grey`). WezTerm freezes its configured colours from the first OSC 4 until that reset, so the restore is unconditional rather than WezTerm-specific.

The reduced multiplexer handshake sends no OSC 4 query, so tmux, zellij, GNU screen, and Herdr sessions record unsupported and keep the fixed static palettes. GNU screen drops OSC 4. The Linux console has 16 palette entries, so it keeps the fixed palettes too. See [Terminal Compatibility](Terminal-Compatibility) for observed terminal evidence and multiplexer graphics rules.

## `NO_COLOR`

With `--color=auto`, a present `NO_COLOR` key selects `grey` output regardless of its value. Any explicit non-`auto` `--color` value overrides `NO_COLOR`. Greyscale output still emits SGR colour codes. No colourless mode exists.

`NO_COLOR` changes the starting mode only, not the detected capability for the colour cycle and not the default palette policy. On a terminal that answered the startup probe, `grey` starts with its scene-fitted ramp, and <kbd>Alt</kbd>+<kbd>P</kbd> can select the static ramp for the session. Kitty, iTerm2, and Sixel ignore the colour mode.
