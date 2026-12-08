# Terminal Compatibility

Nyala detects terminal capabilities at startup and selects the highest-fidelity backend that the terminal supports: Kitty, then iTerm2, then Sixel, then Block. See [Block and Colour Modes](Block-and-Colour-Modes) for Block glyph schemes, colour modes, and OSC 4 palette behaviour.

## Terminals

Block shows the glyph mode that Nyala auto-selects, and `--blocks` overrides it. Yes under Sixel, iTerm2, or Kitty means the protocol works in that terminal, with any build or version requirement noted. Allow-listed (unverified) and Probe or allow-listed (unverified) mean Nyala enables the protocol by probe or allow-list with no recorded live run yet. No can also mean that Nyala disables a protocol to avoid a terminal-side limit. Terminals disagree on the cell-pixel units they report, but Nyala normalises layout density, so every terminal lays out the same page at the same text size.

| Terminal | Block | Sixel | iTerm2 | Kitty | Notes |
| --- | --- | --- | --- | --- | --- |
| Alacritty | Sextant | Yes | No | No | Sixel works in the Sixel-enabled build; stock upstream differs. Built-in sextants can show a one-pixel seam. |
| Contour | Sextant | Yes | No | Yes | Kitty graphics need Contour 0.7 or newer. |
| Foot | Sextant | Yes | No | No | |
| Ghostty | Sextant | No | No | Yes | No Sixel support. |
| iTerm2 | Quadrant | Yes | Yes | Probe (unverified) | Detected by `OSC 1337 ReportCellSize` or `TERM_PROGRAM=iTerm.app`. Sextant is excluded for a 3.5.x vertical-gap seam. Kitty graphics need iTerm2 3.7.3 or newer, and Nyala excludes earlier releases for an upstream GPU texture leak. See the iTerm2 note below. |
| Kitty | Sextant | No | No | Yes | Native protocol. Shared-memory fast path where available, direct PNG fallback. |
| mlterm | Quadrant | Yes | No | No | High-cardinality Block colours can be sparse in the compact-truecolour build; use `--color=256`. |
| Rio | Sextant | No | No | Yes | See the Rio 0.4.x note below. |
| Warp | Quadrant | No | Allow-listed (unverified) | No | Direct-terminal `TERM_PROGRAM=WarpTerminal` allow-list. |
| WezTerm | Sextant | Yes | Allow-listed (unverified) | Yes | Direct-terminal `TERM_PROGRAM=WezTerm` allow-list for iTerm2. Kitty takes precedence over iTerm2 and Sixel in `auto` mode. Sixel is documented as preliminary. |

Direct-terminal iTerm2 (`OSC 1337 File=`) is enabled when the terminal answers `OSC 1337 ReportCellSize` during the full handshake or matches the direct-terminal environment allow-list (`TERM_PROGRAM` in `iTerm.app`, `WarpTerminal`, `WezTerm`, `mintty`, or `vscode`, `LC_TERMINAL` containing `iTerm2`, or non-empty `KONSOLE_VERSION`). iTerm2 3.6.10 has a recorded live run below. Warp and WezTerm remain marked as unverified, and the table above omits Konsole, VS Code, and mintty. `just iterm2-interop` and `just cdp-interop` gate protocol framing and decoding offline.

Sixel frame rates vary widely across terminals because the emulator parser sets the rate rather than Nyala. In an earlier 2560x1600 run before direct Sixel motion adaptation, Nyala's own cost held constant (decode 13.0 to 13.7 ms, encode 28.3 to 30.3 ms) while delivered frames ranged 13x: mlterm 22.9 fps, Alacritty 17.5, foot 8.1, Contour 4.0, WezTerm 1.8. See [Benchmarks and Comparison](Benchmarks-and-Comparison) and [Evolution](Evolution) for the full measurement record.

> [!NOTE]
> **Rio 0.4.x.** Rio advertises Sixel but does not render it, so Nyala excludes Sixel from auto backend selection. Rio's style table caps truecolour, so auto colour uses the xterm-256 palette. `--color=256` and `--color=grey` remain available. `--color=truecolor` is rejected. Kitty graphics work, with the live fps badge omitted.

> [!NOTE]
> **iTerm2.** Nyala omits DEC 2026 synchronised updates on `BackendITerm2`, `BackendBlock`, and `BackendSixel` in iTerm2 (preventing `temporaryDoubleBuffer` brown-placeholder races on `OSC 1337` and frozen-grid stalls on saturated Block and Sixel streams) and disables live adaptive `OSC 4` palette refits on iTerm2 (keeping Block in True Colour under `--color=auto` so asynchronous main-thread colour-table updates do not stall the UI or flash stale palettes). For `iTerm2 < 3.7`, Nyala also scopes a write-scaled post-write settle gate (`34 ms` floor, `4x` write duration, `250 ms` cap) to `BackendITerm2` to prevent iTerm2 3.6.x's upstream Metal brown-placeholder race (`releaseOverwrittenImagesIn:` freeing overwritten `iTermImageMark` codes while Metal has frames in flight); `iTerm2 3.7+` and all other `OSC 1337` terminals remain unthrottled. Nyala excludes Kitty graphics on `iTerm2 < 3.7.3` because earlier releases cache every Kitty frame's `MTLTexture` without eviction.

## Multiplexers

Block works in every multiplexer below. Its glyph mode follows the outer terminal. Nyala uses Block when it cannot verify graphics support.

| Multiplexer | Block | Sixel | iTerm2 | Kitty | Notes |
| --- | --- | --- | --- | --- | --- |
| tmux | Host mode | Automatic when verified | No | Experimental opt-in | Sixel needs tmux 3.6+ built with `--enable-sixel` (3.6b+ recommended) and Sixel support on every client that can view the pane. |
| zellij | Host mode | No | No | No | Sixel blocked by upstream zellij defects. |
| GNU screen | Host mode | No | No | No | No graphics passthrough. |
| Herdr | Host mode | No | No | Direct PNG when verified | Nyala needs a positive Kitty graphics reply and valid cell pixel geometry. |

Nyala reads tmux settings without changing them. The graphics checks run at startup. Restart Nyala after reattaching or changing clients.

### Experimental Kitty graphics in tmux

Prefer native Sixel when Nyala detects it, or use Block. To try Kitty passthrough on tmux 3.6 or later, use an outer terminal that supports Kitty Unicode placeholders. The opt-in is for passthrough, including on tmux 3.8, not native Kitty graphics in development versions of tmux.

Run these commands inside the intended pane:

```sh
tmux set-option -p -t "$TMUX_PANE" allow-passthrough on
NYALA_TMUX_KITTY=1 nyala --backend kitty
```

`NYALA_TMUX_KITTY=1` asserts that the outer terminal supports Kitty Unicode placeholders, because a Kitty graphics query reply alone cannot distinguish placeholder-capable terminals (such as kitty or Ghostty) from terminals without placeholder support. Nyala checks that it runs in the target pane, with valid cell pixel geometry, a page grid of at most 297 columns by 297 rows, and one non-nested attached client that can view the pane. That client needs UTF-8 and truecolour. The pane must have `allow-passthrough on`, not `off` or `all` (because `all` lets hidden windows forward Kitty graphics sequences to the host terminal), and the server must have an `input-buffer-size` of at least 8192 bytes. The Kitty transport uses direct PNG, not shared memory.

After those checks pass, Nyala sends one wrapped Kitty direct probe through tmux passthrough and enables Kitty on an `;OK` reply. Nyala parses standard replies and replies whose APC introducer or ST terminator tmux `extended-keys` rewrites in `xterm` or `csi-u` format. If the pane starts unfocused or in a background window, the startup probe goes unanswered: a visible unfocused split forwards the query but tmux delivers the reply to the active pane, and a hidden window suppresses passthrough under `allow-passthrough on`. Nyala then starts on Sixel or Block and enables DEC mode `1004` focus reporting only for that pending probe. When tmux has `focus-events on` and the pane gains focus, Nyala retries the probe once on `CSI I`, promotes Kitty on `;OK` in automatic mode, and disarms mode `1004`.

Each Nyala instance scopes its two Kitty double-buffer image IDs deterministically to its process ID in `[0x800000, 0xffffff]` and deletes only its own IDs (`d=I`), never all host images (`d=a`). Concurrent Nyala panes in the same tmux session hold disjoint host image IDs, and switching backend, closing, or terminating one pane leaves other panes' images intact.

Pane switches inside the same window keep visible panes updating under `allow-passthrough on`. Switching to another window hides placeholder cells while the host terminal retains the uploaded image until deleted. If a hidden window repaints while `allow-passthrough on` drops its passthrough transmit, returning to that window can show placeholders for the untransmitted ID until the next visible repaint (such as scroll, input, reload, or resize). Entering tmux `copy-mode` keeps the live image intact and scrolls placeholder cells with pane content. Exiting `copy-mode` restores the pane.

Nested tmux, multiple viewing clients, `allow-passthrough off` or `all`, `--kitty-transport shm`, and panes larger than 297 columns or 297 rows fail the check. When a check fails, `--backend kitty` reports that Kitty is unavailable. Omit `--backend kitty` to let Nyala choose native Sixel or Block. Resizing an active Kitty pane past 297 columns or 297 rows exits with an error after deleting that instance's host images. Increase the terminal font size, use a smaller pane, or start Nyala with `--backend block`.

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

### iTerm2 inline images

The direct-terminal `OSC 1337 File=` backend uses the `OSC 1337 ReportCellSize` probe and the environment allow-list in [`internal/viewer/detect.go`](https://github.com/wimpysworld/nyala/blob/main/internal/viewer/detect.go).

| Terminal | Version | Font path | Multiplexer | Mode | Result |
| --- | --- | --- | --- | --- | --- |
| iTerm2 | 3.6.10 | macOS default (`10x20px`) | none | iTerm2 JPEG q90 (`--backend=iterm2`) | Normal browsing (BBC News) and WebGL Aquarium (`22.6 fps` @ `1250x700`, `11.4 fps` @ `1890x1180` over 30 s under the `iTerm2 < 3.7` settle gate) render without brown placeholder flashes. Owner-tested 2026-12-08 |
| iTerm2 | 3.6.10 | macOS default (`10x20px`) | none | Block True Colour (`--backend=block`) | WebGL Aquarium (`62.5 fps` @ `1250x700`, `23.0 fps` @ `1890x1180` over 30 s with DEC 2026 and adaptive `OSC 4` disabled) renders cleanly without palette flashes or hitches. Owner-tested 2026-12-08 |
| iTerm2 | 3.6.10 | macOS default (`10x20px`) | none | Sixel (`--backend=sixel`) | WebGL Aquarium (`41.9 fps` @ `1250x700`, `30.9 fps` @ `1890x1180` over 30 s, motion-adapted up to `2x`, with DEC 2026 disabled) renders cleanly without brown flashes or timeout stalls. Owner-tested 2026-12-08 |

### Kitty graphics passthrough in tmux

| Terminal | Version | Font path | Multiplexer | Mode | Result |
| --- | --- | --- | --- | --- | --- |
| kitty | 0.49.1 | headless `Screen` + `GraphicsManager` | tmux 3.8 (`allow-passthrough on`, `input-buffer-size` 1048576) | Kitty direct PNG (`U=1` placeholders) | Focused startup (`extended-keys` `off`, `xterm`, `csi-u`), frame replacement, `resize-pane`, Block round-trip, `Ctrl+Q` and `SIGTERM` cleanup, two-pane PID isolation, unfocused split and background-window `CSI I` promotion (`focus-events on`), and `copy-mode` verified. Fallback verified for `allow-passthrough off`, `allow-passthrough all`, nested tmux, and grid over 297x297. Automated live test 2026-12-05 |

Ghostty 1.3.1 was not live-tested headlessly because no X11 or Wayland display was available in the test environment.
