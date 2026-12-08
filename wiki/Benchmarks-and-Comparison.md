# Benchmarks and Comparison

This page records live WebGL Aquarium throughput measurements for Nyala across Linux and macOS, alongside source-verified architecture and fidelity comparisons against other terminal web browsers.

Terminal browsers tackle a hard problem through genuinely different designs: patched Chromium, patched Electron, CEF windowless rendering, Servo, a Firefox extension, and headless Chromium over the Chrome DevTools Protocol (CDP). Nyala builds directly on ideas proven in prior art, including Browsh's separation of crisp terminal text from the page bitmap (and its 9 CSS px column anchor) and Carbonyl's sub-cell pixel model, both noted in [`ARCHITECTURE.md`](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md).

## Live benchmark results

All Nyala results below measure the WebGL Aquarium workload over 30-second runs on real host terminals via `just bench-live`. Figures report mean output frames per second flushed to the PTY. Kitty, Block, and iTerm2 run uncapped so Chromium sets the pace. Sixel runs at its default 60 fps cap and engages write-pressure motion adaptation above `1280x720` while keeping the full 256-colour adaptive palette intact and settling back to `1.0x` on idle.

### Linux (`linux/amd64`)

Measured on an AMD Ryzen AI Max+ 395 with Radeon 8060S, Chromium `158.0.8127.88`, Go `1.26.11`, at commit `a488464` (`just bench-live backend=all`, 24 runs).

| Terminal | Backend | `1280x720` | `1920x1200` | `2560x1440` | `3440x1440` |
|---|---|---|---|---|---|
| kitty 0.49.1 | Kitty | 100.3 fps | 98.2 fps | 79.3 fps | 62.2 fps |
| kitty 0.49.1 | Block | 100.8 fps | 99.5 fps | 83.0 fps | 64.8 fps |
| Ghostty 1.3.1 | Kitty | 100.1 fps | 99.2 fps | 79.3 fps | 62.9 fps |
| Ghostty 1.3.1 | Block | 99.6 fps | 99.4 fps | 80.5 fps | 64.7 fps |
| Alacritty | Block | 99.5 fps | 98.0 fps | 82.4 fps | 64.2 fps |
| Alacritty | Sixel | 60.0 fps | 35.8 fps | 34.7 fps | 28.0 fps |

<details>
<summary>Full Linux stage timings and frame counts (24 runs)</summary>

Cell sizes: kitty `13x27 px`, Ghostty `13x26 px`, Alacritty `13x27 px`. Sixel runs native `1.0x` at `1280x720`, motion-adapted up to `1.5x` at `1920x1200`, and up to `2.0x` at `2560x1440` and `3440x1440`.

| Window | Surface | Terminal | Backend | Mean | Median | Decode / Encode / Write | Delivered |
|---|---|---|---|---|---|---|---|
| `1280x720` | `1274x702` | kitty 0.49.1 | Kitty | 100.3 fps | 103.7 fps | 4.1 / 0.2 / 0.0 ms | 3003 / 3004 (100.0%) |
| `1920x1200` | `1911x1188` | kitty 0.49.1 | Kitty | 98.2 fps | 100.8 fps | 9.1 / 0.5 / 0.0 ms | 2941 / 2944 (99.9%) |
| `2560x1440` | `2548x1431` | kitty 0.49.1 | Kitty | 79.3 fps | 86.7 fps | 12.9 / 0.9 / 0.0 ms | 2382 / 2400 (99.2%) |
| `3440x1440` | `3432x1431` | kitty 0.49.1 | Kitty | 62.2 fps | 72.4 fps | 18.5 / 1.1 / 0.0 ms | 1867 / 1949 (95.8%) |
| `1280x720` | `1274x702` | Ghostty 1.3.1 | Kitty | 100.1 fps | 103.4 fps | 4.2 / 0.2 / 0.0 ms | 3005 / 3006 (100.0%) |
| `1920x1200` | `1911x1196` | Ghostty 1.3.1 | Kitty | 99.2 fps | 100.2 fps | 9.2 / 0.5 / 0.0 ms | 2981 / 2983 (99.9%) |
| `2560x1440` | `2548x1430` | Ghostty 1.3.1 | Kitty | 79.3 fps | 82.5 fps | 13.4 / 0.8 / 0.0 ms | 2376 / 2393 (99.3%) |
| `3440x1440` | `3432x1430` | Ghostty 1.3.1 | Kitty | 62.9 fps | 68.8 fps | 17.7 / 1.1 / 0.0 ms | 1888 / 1918 (98.4%) |
| `1280x720` | `1274x702` | kitty 0.49.1 | Block | 100.8 fps | 101.7 fps | 3.1 / 0.5 / 0.2 ms | 3024 / 3021 (100.1%) |
| `1920x1200` | `1911x1188` | kitty 0.49.1 | Block | 99.5 fps | 104.4 fps | 6.6 / 1.1 / 0.4 ms | 2990 / 2988 (100.1%) |
| `2560x1440` | `2548x1431` | kitty 0.49.1 | Block | 83.0 fps | 84.6 fps | 10.2 / 1.4 / 0.7 ms | 2488 / 2487 (100.0%) |
| `3440x1440` | `3432x1431` | kitty 0.49.1 | Block | 64.8 fps | 69.6 fps | 13.7 / 1.7 / 1.1 ms | 1948 / 1961 (99.3%) |
| `1280x720` | `1274x702` | Ghostty 1.3.1 | Block | 99.6 fps | 101.9 fps | 3.2 / 0.5 / 1.4 ms | 2992 / 2990 (100.1%) |
| `1920x1200` | `1911x1196` | Ghostty 1.3.1 | Block | 99.4 fps | 102.3 fps | 7.2 / 1.1 / 3.4 ms | 2986 / 2986 (100.0%) |
| `2560x1440` | `2548x1430` | Ghostty 1.3.1 | Block | 80.5 fps | 82.8 fps | 10.7 / 1.5 / 6.0 ms | 2418 / 2424 (99.8%) |
| `3440x1440` | `3432x1430` | Ghostty 1.3.1 | Block | 64.7 fps | 68.9 fps | 14.1 / 1.8 / 8.2 ms | 1941 / 1951 (99.5%) |
| `1280x720` | `1274x702` | Alacritty | Block | 99.5 fps | 101.4 fps | 3.2 / 0.6 / 0.2 ms | 2988 / 2985 (100.1%) |
| `1920x1200` | `1911x1188` | Alacritty | Block | 98.0 fps | 103.0 fps | 6.5 / 1.0 / 0.4 ms | 2942 / 2941 (100.0%) |
| `2560x1440` | `2548x1431` | Alacritty | Block | 82.4 fps | 83.5 fps | 10.2 / 1.4 / 0.7 ms | 2475 / 2473 (100.1%) |
| `3440x1440` | `3432x1431` | Alacritty | Block | 64.2 fps | 71.8 fps | 13.8 / 1.8 / 0.9 ms | 1929 / 1936 (99.6%) |
| `1280x720` | `1274x702` | Alacritty | Sixel | 60.0 fps | 59.9 fps | 2.8 / 7.2 / 1.7 ms | 1801 / 1802 (99.9%) |
| `1920x1200` | `1911x1188` | Alacritty | Sixel | 35.8 fps | 35.5 fps | 6.3 / 7.1 / 27.5 ms | 1076 / 1805 (59.6%) |
| `2560x1440` | `2548x1431` | Alacritty | Sixel | 34.7 fps | 34.9 fps | 9.3 / 7.5 / 28.7 ms | 1042 / 1801 (57.9%) |
| `3440x1440` | `3432x1431` | Alacritty | Sixel | 28.0 fps | 28.0 fps | 11.9 / 8.9 / 35.7 ms | 839 / 1804 (46.5%) |

</details>

### macOS (`darwin/arm64`)

Measured on an Apple M2 Pro, Go `1.26.11`, at commit `b248a61` (`just bench-live aquarium duration=30s backend=all`, 14 runs). On iTerm2 `3.6.10`, Nyala applies its `< 3.7` `OSC 1337` settle gate to prevent Metal placeholder flashes, omits DEC 2026 on iTerm2, disables adaptive `OSC 4` on Block, and excludes Kitty below `3.7.3` to avoid an upstream GPU texture leak. Numbers for iTerm2 `3.7.3+` (unthrottled `OSC 1337` and Kitty graphics) will be added once tested on host hardware.

| Terminal | Backend | `1280x720` | `1920x1200` |
|---|---|---|---|
| Ghostty 1.4.0 | Kitty | 97.1 fps | 94.4 fps |
| Ghostty 1.4.0 | Block | 99.2 fps | 95.5 fps |
| Alacritty | Block | 95.8 fps | 92.9 fps |
| Alacritty | Sixel | 50.2 fps | 38.9 fps |
| iTerm2 3.6.10 | Block | 62.5 fps | 23.0 fps |
| iTerm2 3.6.10 | Sixel | 41.9 fps | 30.9 fps |
| iTerm2 3.6.10 | iTerm2 | 22.6 fps | 11.4 fps |

<details>
<summary>Full macOS stage timings and frame counts (14 runs)</summary>

Cell sizes: Ghostty `10x20 px`, Alacritty `9x20 px`, iTerm2 `10x20 px`. Sixel runs native `1.0x` at `1280x720` and motion-adapted up to `2.0x` at `1920x1200`.

| Window | Surface | Terminal | Backend | Mean | Median | Decode / Encode / Write | Delivered |
|---|---|---|---|---|---|---|---|
| `1280x720` | `1270x700` | Ghostty 1.4.0 | Kitty | 97.1 fps | 87.9 fps | 4.5 / 0.3 / 0.0 ms | 2916 / 2917 (100.0%) |
| `1920x1200` | `1910x1180` | Ghostty 1.4.0 | Kitty | 94.4 fps | 96.4 fps | 9.9 / 0.9 / 0.0 ms | 2836 / 2838 (99.9%) |
| `1280x720` | `1270x700` | Ghostty 1.4.0 | Block | 99.2 fps | 111.8 fps | 3.5 / 0.3 / 0.8 ms | 2980 / 2979 (100.0%) |
| `1920x1200` | `1910x1180` | Ghostty 1.4.0 | Block | 95.5 fps | 103.5 fps | 7.9 / 0.7 / 2.2 ms | 2868 / 2869 (100.0%) |
| `1280x720` | `1278x720` | Alacritty | Block | 95.8 fps | 100.7 fps | 3.9 / 0.5 / 1.2 ms | 2873 / 2871 (100.1%) |
| `1920x1200` | `1917x1200` | Alacritty | Block | 92.9 fps | 96.3 fps | 8.3 / 1.3 / 3.6 ms | 2789 / 2789 (100.0%) |
| `1280x720` | `1278x720` | Alacritty | Sixel | 50.2 fps | 48.5 fps | 3.7 / 7.3 / 16.7 ms | 1509 / 1801 (83.8%) |
| `1920x1200` | `1917x1200` | Alacritty | Sixel | 38.9 fps | 38.9 fps | 8.2 / 5.3 / 24.9 ms | 1170 / 1803 (64.9%) |
| `1280x720` | `1250x700` | iTerm2 3.6.10 | Block | 62.5 fps | 63.6 fps | 3.4 / 0.3 / 14.7 ms | 1878 / 2893 (64.9%) |
| `1920x1200` | `1890x1180` | iTerm2 3.6.10 | Block | 23.0 fps | 20.7 fps | 8.5 / 0.8 / 41.8 ms | 689 / 2872 (24.0%) |
| `1280x720` | `1250x700` | iTerm2 3.6.10 | Sixel | 41.9 fps | 39.6 fps | 3.6 / 7.2 / 21.8 ms | 1258 / 1805 (69.7%) |
| `1920x1200` | `1890x1180` | iTerm2 3.6.10 | Sixel | 30.9 fps | 28.6 fps | 7.8 / 5.1 / 31.5 ms | 926 / 1800 (51.4%) |
| `1280x720` | `1250x700` | iTerm2 3.6.10 | iTerm2 | 22.6 fps | 23.1 fps | 0.0 / 0.1 / 8.3 ms | 678 / 2977 (22.8%) |
| `1920x1200` | `1890x1180` | iTerm2 3.6.10 | iTerm2 | 11.4 fps | 11.2 fps | 0.1 / 0.1 / 17.2 ms | 342 / 2890 (11.8%) |

</details>

### Sixel throughput progression

Before AVX2/NEON pixel mapping and write-pressure motion adaptation, fixed `1.0x` Sixel at `2560x1440` took 25.5 ms to encode against a 51.1 ms terminal write on Alacritty 0.17.0, yielding `19.4 fps`. Uncapping Sixel made it slower (16.9 fps on Alacritty, 20.7 fps on mlterm 3.9.4) because parser contention drove encode to 33.7 ms and write to 58.9 ms. With SIMD mapping and bounded motion adaptation, Alacritty encode drops to 7.5 ms and write to 28.7 ms, reaching `34.7 fps` at `2560x1440` while holding strictly native `1.0x` at `60.0 fps` on `1280x720`.

### Cross-browser measurements (`2560x1440`)

Measured on Linux at `2560x1440` running WebGL Aquarium over 30 seconds.

| Browser | Backend | Terminal | Achieved FPS | Notes |
|---|---|---|---|---|
| **Nyala** | Block (sextant, truecolour) | kitty 0.49.1 | 83.0 fps | Full terminal pixels, crisp DOM text overlay |
| **Nyala** | Kitty graphics (SHM) | kitty 0.49.1 / Ghostty 1.3.1 | 79.3 fps | Full terminal pixels, 99.2% to 99.3% frames delivered |
| **Nyala** | Sixel | Alacritty | 34.7 fps | Default 60 fps cap, motion-adapted up to `2.0x` (`1.0x` idle) |
| Carboxyl | Unicode quadrants | Alacritty 0.17.0 | 422.5 fps | Median 345.5 fps. Renders ~25% of Nyala's pixels (~325% zoom, 216 colours) and required a local patch to uncap |
| Casty | Kitty graphics (inline PNG) | kitty 0.47.0 | <= 10 fps | Visual upper bound (no FPS instrumentation), with persistent frame strobing |

Brow6el is absent from this table because its default launch flags disable GPU compositing without enabling SwiftShader, so the WebGL canvas fails to initialise (details in its section below).

## Architecture and fidelity comparison

### Engine and backend matrix

| Project | Browser and frame source | Terminal backends | Update model | Evidence status |
|---|---|---|---|---|
| **Nyala** | Headless Chromium over CDP. Block and Sixel receive JPEG q90. Shared-memory Kitty captures JPEG q90 and sends raw RGBA. Direct Kitty passes CDP PNG through. iTerm2 passes CDP JPEG q90 through verbatim. | Block, Kitty, iTerm2, Sixel | Full accepted frames. Block adds a first-writer-wins text overlay. | Measured live output, this page. |
| Carbonyl, original | Patched Chromium sends shared-memory BGRA pixels and Chromium damage rectangles to the renderer. | Unicode quadrant cells and a release-era bitmap mode | Damage rectangles constrain pixel-to-cell work. A cell double buffer emits changed cells, with cursor and SGR state reuse. | Archived upstream at Chromium 111.0.5511.1. Source audit at [`ab80a27`](https://github.com/fathyb/carbonyl/blob/ab80a27/src/output/renderer.rs). |
| Carbonyl, jmagly fork | Maintained patched Chromium fork. Its bridge supplies BGRA frames to terminal image encoders. | Unicode quadrant cells, Sixel, Kitty, iTerm2 | The cell path retains damage-aware incremental output. The added image paths encode full live frames. | Image backends added after the latest tagged alpha in [`026485b`](https://github.com/jmagly/carbonyl/commit/026485b). Source audit at [`74e028e`](https://github.com/jmagly/carbonyl/blob/74e028ee3800b33eb93bd80d996bef7c9852e375/src/output/terminal_image.rs). |
| Carboxyl, Servo branch | Servo 0.4 software rendering. Each paint reads the full viewport as RGBA. | Unicode quadrant cells through Ratatui. Sixel and Kitty remain TODO items. | Ratatui diffs cells before flushing, so unchanged cells cost no terminal bytes. Servo, input, and UI use separate threads. | Measured output, plus source audit at [`4cf8858`](https://github.com/carboxyl-rs/carboxyl/blob/4cf88581b3e50f109ec504069fdb92e6516f4f31/src/output/browser_widget.rs). |
| Casty | Chrome Headless Shell over CDP. A quarter-resolution JPEG q30 screencast detects change, then a separate full-resolution screenshot supplies output. | Kitty | A serial capture guard drops screencast events while capture is active. Output is lossless PNG on kitty, Ghostty, and WezTerm, because the terminal detection that would select JPEG fails there. | Source audit at [v1.2.2](https://github.com/sanohiro/casty/blob/v1.2.2/lib/browser.js). Observed bound only; no FPS instrumentation exists. |
| Brow6el | CEF windowless rendering supplies full-resolution BGRA pixels and dirty rectangles. | Sixel, Kitty | Kitty sends full-frame lossless RGB in double-buffered image IDs. Sixel defaults to full-frame monolithic output; tiling exists but is off by default. | Source audit at [`771c650`](https://codeberg.org/janantos/brow6el/src/commit/771c650e49136de9dd2c4a686d521191bc2e7edd/src/kitty_renderer.cpp). |
| Browsh | Firefox WebExtension `drawWindow` capture sends visible RGB data as JSON over WebSocket. Go combines vertical pixel pairs into half-block cells. | Unicode half-block cells | Text is blanked before capture and every glyph is redrawn as a real terminal character, keeping graphics and text separate. | Source audit at [`499ef38`](https://github.com/browsh-org/browsh/blob/499ef386d45cd1e2b5457dd04887c017f77b7e27/webext/src/dom/graphics_builder.js). |
| terminal-browser | Patched Electron 45.5.0 (11 custom patches). macOS reads BGRA from GPU `IOSurface` shared textures; Linux reads BGRA from patched software SHM frames or `NativeImage.toBitmap()`. Popups stream CDP PNG screencasts. | Kitty graphics only (SHM `t=s`, file `t=f`/`t=t`, zlib inline `t=d`, tmux Unicode placeholders, and a direct Herdr socket stream) | A Rust compositor blits BGRA to lossless 32-bit RGBA alongside React-driven chrome. Inside `Patched`, Ghostty >= 1.2 and kitty emit up to 32 z-ordered dirty-rectangle patches per frame (96-ID pool), 256 px tiles, and 128 px `ScrollTree` cached strips repositioned with `a=p`. Rex runs tiled mode inside `Patched` with scaled tiles (256 px base) and scaled `ScrollTree` strips (128 px base), without dirty-rectangle patches. Other terminals and tmux send full frames. | Source audit at [`60696b7`](https://github.com/zenbu-labs/terminal-browser/blob/60696b7d3322959b1e634794f90f3280d7400d33/pixel/engine/crates/pixel-kitty/src/present/mod.rs). No reproducible benchmark numbers are published. |

### Resolution, text, and colour

| Browser | Renders at | Text layer | Colour |
|---|---|---|---|
| **Nyala** | `cols*cellW` x `rows*cellH`, the full terminal surface | Crisp glyphs on Block, real page typography on Kitty, iTerm2, and Sixel | Truecolour, detected |
| terminal-browser | `cols*cellW` x `rows*cellH`, less toolbar (`round(2.1*basePx)`), default padding or border, and docked DevTools | None for web content, pixels only | 32-bit lossless RGBA (`f=32`), optional transparency |
| Brow6el | Full surface, less one row | None, pixels only | 24-bit RGB, lossless on Kitty |
| Casty | Full surface, less one row, page zoomed `cellW/8` | None, pixels only | Lossless PNG |
| Carboxyl | `cols*6.5` x `rows*13`, about 325% zoom | None, pixels only | 216-colour cube |
| Carbonyl | `cols*2` x `(rows-1)*4`, about 152% zoom | Glyphs, but all page typography forced to one monospace size | Truecolour, detected |
| Browsh | `cols` x `rows*2` | Glyphs, but every element forced to 15 px | Truecolour, forced |

At a 200 by 50 terminal with 13 by 27 pixel cells, those formulas produce roughly 3.5 million pixels per frame for Nyala, 3.4 million for Brow6el and Casty, 3.37 million for terminal-browser (with default chrome: `basePx` is 20.45 px for its bundled `JetBrainsMono-Regular.ttf` at 1.32x line height, giving a 43 px toolbar and `2587 x 1303` after 13 px horizontal and 4 px bottom padding), 845 thousand for Carboxyl, 78 thousand for Carbonyl, and 20 thousand for Browsh.

### Design trade-offs

Nyala is the only terminal browser in this group that delivers both full-resolution pixel graphics (Kitty, iTerm2, and Sixel) and a crisp-text Unicode cell backend for any TTY, while running against stock system Chromium with zero custom browser patches.

Different projects make deliberate engineering trades along the pixel pipeline:

- **Wire format and throughput:** Nyala's direct Kitty transport (`t=d`) passes lossless CDP PNG through verbatim. On Kitty shared memory (`t=s`), Nyala captures JPEG q90 (49.0 dB PSNR, 0.998 SSIM) so decode keeps pace with 62 to 100 fps live rendering. Brow6el (`f=24` RGB), terminal-browser (`f=32` RGBA with dirty-rectangle patches and cached scroll strips), and Casty (PNG) transmit lossless pixels on their Kitty paths instead.
- **Typography on cell backends:** Nyala renders real page typography on Kitty, iTerm2, and Sixel, and forces a single monospace font size only on Block so DOM glyphs snap cleanly onto terminal columns (see [`ARCHITECTURE.md`](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md)). Carbonyl and Browsh force one monospace size everywhere.

## Why Nyala benchmarks at native resolution

Aggressive downscaling can inflate headline frame rates while hiding real costs in browser capture, decoding, pixel mapping, transport, and terminal drawing. Three projects cut the raster by design: Carboxyl magnifies to about 325%, Carbonyl renders a fixed 2 by 4 pixels per cell at about 152% zoom, and Browsh collapses 90 CSS pixels into each output pixel. None of those three can be configured out of downscaling. Casty zooms the layout viewport (`cellW/8`), showing less page at the same pixel count without discarding pixels.

Brow6el, terminal-browser, and Nyala all render full terminal pixels at native scale by default. Holding Kitty, iTerm2, and Block at full `1.0x` terminal resolution during optimisation exposed every genuine bottleneck and led directly to Nyala's biggest wins: persistent shared-memory Kitty double-buffering, zero-decode direct Kitty and iTerm2 passthrough, decoder-native YCbCr composition, AVX2/NEON pixel kernels, and pooled SIMD base64 decoding (see [Evolution](Evolution)).

Sixel is the single exception because serial terminal parsers cap full-resolution streams well below 30 fps on large surfaces. Nyala's write-pressure motion ladder keeps the full 256-colour adaptive palette intact, steps smoothly through `1.25x` to `2.0x` only while terminal writes exceed the 30 fps budget, and settles sharply back to native `1.0x` as soon as motion stops.

## Published claims vs measured output

Several performance figures circulate in project READMEs and release notes without a stated workload, hardware, or measurement method. They are recorded here for context alongside the measured figures above.

| Project | Published claim | Classification |
|---|---|---|
| Carbonyl, original | README states 60 FPS and 0% CPU at idle. | Configured ceiling. Matches the default `--fps 60` output gate. |
| Carbonyl, original | v0.0.3 notes report about 40 FPS for bitmap mode at 1080p on an unspecified M1. | Achieved FPS without stated M1 model, workload, or method. |
| Carbonyl, original prototype | About 5 FPS at 400% CPU, later around 15% while scrolling. | Early development observations. |
| Carbonyl, jmagly fork | Fixed-fixture payloads: 1,135,440 bytes Kitty and 133,180 bytes Sixel at 1280x800. | Payload sizes, not frame rates. |
| Carboxyl | 60 FPS and 1% idle on the Servo branch. | Configured ceiling without hardware, resolution, workload, or terminal. Superseded by the measurement above. |
| Third party | Carbonyl felt faster and more responsive than Browsh. | Subjective impression, no timings. |
| terminal-browser | `pixel` website lists "120 fps pixel perfect graphics in the terminal". | Configured ceiling / marketing copy without stated hardware, terminal, or workload. Default `setFrameRate` tracks display refresh up to 240 Hz (`pixel/packages/pixel/src/web/frame-rate.ts:32-36`). |
| terminal-browser | README states it reads pixels directly from the GPU and renders smoothly without dropping any frames (`README.md:88`). | macOS uses GPU `IOSurface` capture, whereas Linux uses software SHM frames (`offscreen.ts:9-16`), and frames coalesce in `SurfaceMailbox` (`surface.rs:58-80`). |

## Per-browser source audits

### Carboxyl

Servo, `servo-dev` at [`4cf8858`](https://github.com/carboxyl-rs/carboxyl/tree/servo-dev).

- **Magnifies by default.** The Servo viewport is `cols * 6.5` by `rows * 13.0` pixels (`src/output/window.rs:38-42`), documented as reproducing a 325% zoom. On the Aquarium's 1024x1024 canvas the viewport is roughly 650 px tall, so the canvas is clipped rather than fitted.
- **Point-samples four corners per cell** with no filtering (`src/output/browser_widget.rs:142`). Nyala box-averages.
- **Truecolour is unreachable.** `src/browser/servo.rs:69` reads `true_color: u32::from(available_color_count()) >= TRUE_COLOR_COUNT`. The function returns a `u16` (maximum 65535), while the constant is `1<<24` (16777216). Output therefore always falls back to the xterm 6x6x6 cube of 216 colours even when `COLORTERM=truecolor` is set.
- **Default cap is `--fps 60`**, derived as `1000/fps` in whole milliseconds (16 ms, or 62.5 fps). Passing `--fps 1001` yields a zero budget and removes the cap.
- **Uncapped output starves input handling.** The terminal saturates so that the quit key stops responding.
- **Cell diffing.** Ratatui diffs cells before flushing, so unchanged cells cost no terminal bytes.

### Carbonyl

fathyb at [`ab80a27`](https://github.com/fathyb/carbonyl/blob/ab80a27/src/output/renderer.rs), and the jmagly fork at [`74e028e`](https://github.com/jmagly/carbonyl/blob/74e028ee3800b33eb93bd80d996bef7c9852e375/src/output/terminal_image.rs).

- **Fixed 2 by 4 device pixels per terminal cell.** The framebuffer is `cols * 2` by `(rows - 1) * 4` regardless of the terminal's real cell size, because `auto_scale` is false and the cell size is hardcoded to 8 by 16 (`src/output/window.rs:80-97`).
- **About 152% zoom.** A device scale factor of 0.38 comes from a hardcoded 1.5 zoom, giving a CSS viewport of `cols * 5.26` by `(rows - 1) * 10.53`. The LoDPI patch (`chromium/patches/chromium/0006-Setup-display-DPI.patch`) removes Chromium's 0.5 device-scale-factor floor.
- **60 FPS is an enforced output gate.** It is the default `--fps` value (`src/cli/cli.rs:40`), applied by a `frame_duration` timer in the render thread that limits terminal writes (`src/output/frame_sync.rs:13`, `src/output/render_thread.rs:61-103`).
- **Sub-cell sampling is a box average** of 8 pixels per cell (`src/output/renderer.rs:157-173`), binarised to two colours per cell.
- **Forces every element to a fixed-size monospace font** and disables glyph rasterisation (`chromium/patches/chromium/0010`, `patches/skia/0001`). Text decorations are compiled out unconditionally (`0007`).
- **Colour detection.** Uses truecolour on `COLORTERM`, else a DECRQSS probe, else xterm-256.
- **jmagly fork.** Keeps the 2 by 4 framebuffer, font override, and 60 fps gate, while setting device scale factor to 1.0 (`cols * 2` by `(rows - 1) * 4` CSS viewport, increasing magnification).

### Brow6el

At [`771c650`](https://codeberg.org/janantos/brow6el/src/commit/771c650e49136de9dd2c4a686d521191bc2e7edd/src/kitty_renderer.cpp).

- **Renders native terminal pixels.** Queries the terminal's real pixel size and renders a CEF viewport of that exact size, less one text row, at device scale factor 1.0 and page zoom 1.0 (`src/terminal_detector.cpp:19-27`, `src/browser_client.cpp:108-113`).
- **Lossless Kitty path.** Sends uncompressed 24-bit RGB (`f=24`, `src/kitty_renderer.cpp:257-303`).
- **Sixel path.** Quantises to a 256-colour adaptive palette with Floyd-Steinberg dithering. Tiled rendering defaults to false (`profile_config.h:72`), so default Sixel output is full-frame monolithic.
- **Hardcoded 30 fps CEF ceiling.** `windowless_frame_rate` is hardcoded to 30 (`src/main.cpp:459`) with no flag or config key. Its README sample config differs from code defaults (zoom 2.5 vs 1.0, tiling true vs false).
- **WebGL disabled by default flags.** `createDefaultCefFlagsConfig` writes `disable-gpu` and `disable-gpu-compositing` into `~/.brow6el/cef_flags.conf` on first run (`src/config.h:152-155`), and they reach every launch (`src/browser_app.h:24-31`). In Chromium 148 (`download_cef.sh:6`), `--disable-gpu` leaves `GpuMode::DISPLAY_COMPOSITOR` with SwiftShader fallback off by default (`kAllowSwiftShaderFallback`, `ui/gl/gl_features.cc:293`). Because Brow6el passes neither `--enable-unsafe-swiftshader` nor `--use-angle=swiftshader`, WebGL, WebGL2, WebGPU, and hardware video decode fail to initialise while Canvas 2D and CSS animations continue on CPU. On the Aquarium page, Chromium reports `GL_VENDOR = Disabled` and `GL_RENDERER = Disabled`. Unlike Brow6el's default config, Nyala enables GPU acceleration with a SwiftShader fallback so WebGL works out of the box on both GPU and headless hosts.

### Casty

At [v1.2.2](https://github.com/sanohiro/casty/blob/v1.2.2/lib/browser.js).

- **Native pixel grid.** Renders one image pixel per terminal pixel, applying a page zoom of `cellWidth / 8` so the CSS layout width stays `cols * 8` pixels regardless of font size (`bin/casty.js:74-81`, `lib/browser.js:257-265`).
- **Screencast as change detector only.** The quarter-resolution JPEG q30 screencast discards its `data` field (`lib/browser.js:370-383`). Every displayed frame comes from a separate full-resolution `Page.captureScreenshot`.
- **Inline PNG fallback on kitty, Ghostty, and WezTerm.** Casty's transport check reads only `TERM_PROGRAM` (`lib/kitty.js:47-56`). Because kitty does not set `TERM_PROGRAM`, it takes the inline path instead of file transport, forcing PNG with no JPEG motion path or 500 ms refine step (`lib/browser.js:323-325`, `:339-340`).
- **Capture interval.** A hardcoded 50 ms minimum interval caps capture at 20 attempts per second (`lib/browser.js:31`), and the project's own notes record about 12 fps in practice. On kitty 0.47.0 at `2560x1440` running WebGL Aquarium, delivered output was visibly 10 fps or lower while the page's internal counter reported about 30 fps.
- **Persistent strobing on inline transfer.** Casty reuses a single Kitty image ID (`i=1`, `lib/kitty.js:113`, `:127`, `:137`) with no DEC 2026 synchronised update. When the first 4096-byte chunk of a replacement frame arrives in kitty, `handle_add_command` frees existing placements for `i=1` (`kitty/graphics.c`), leaving the screen blank until the final chunk lands. Nyala avoids this by alternating two Kitty image IDs, placing the next frame before deleting the previous one, and wrapping each frame in DEC 2026.

### Browsh

At [`499ef38`](https://github.com/browsh-org/browsh/blob/499ef386d45cd1e2b5457dd04887c017f77b7e27/webext/src/dom/graphics_builder.js).

- **Output raster is `cols` by `rows * 2` pixels.** The Firefox window is `cols * 9` by `(rows + 1) * 20` CSS px and downscaled by 1/9 horizontally and 1/10 vertically, collapsing 90 CSS pixels into each output pixel. Gecko filters the downscale.
- **Separate text layer.** Forces every element to a 15 px block-glyph font (`webext/assets/styles.css`), blanks text before capture, and redraws every glyph as a real terminal character. Headings and body copy render at the same size and `white-space: pre` formatting is lost.
- **Colour and cadence.** Forces 24-bit colour via `TERM=xterm-truecolor`. Ships with `small_pixel_frame_rate = 250` ms as its default capture interval.

### terminal-browser

At [`60696b7`](https://github.com/zenbu-labs/terminal-browser/tree/60696b7d3322959b1e634794f90f3280d7400d33).

- **Full terminal pixels by default.** Reads pixel geometry from `TIOCGWINSZ` refined by `CSI 16t` (`pixel/engine/crates/pixel-terminal/src/backend.rs:79-94`), less the rasterised toolbar (`round(2.1*basePx)`), default padding or border, and docked DevTools (`browser/src/session/layout.ts:104-144`). Optional downscaling exists through `PIXEL_RENDER_SCALE` and `PIXEL_MAX_PIXELS`.
- **Kitty graphics only.** `pixel-kitty` supports POSIX shared memory (`t=s`) with a pre-faulting pool, file transfer (`t=f`/`t=t`), zlib inline base64 (`t=d`, `o=z`), tmux Unicode placeholders, and a direct Herdr Unix-socket stream. There is no Sixel, iTerm2 `OSC 1337`, or character-cell web renderer (`CellsPresenter` draws a `"web view"` placeholder box).
- **Patched Electron 45.5.0 with platform-split capture.** Eleven patches in `pixel/electron/patches/0001..0011` add Linux software SHM offscreen frames, Wayland DPR, macOS VSync, wheel phase, and Chromium `ScrollTree` metadata. macOS reads BGRA from GPU `IOSurface` textures (`offscreen.ts:9-11`), whereas Linux reads software SHM or `NativeImage.toBitmap()` (`offscreen.ts:12-16`). Popups use CDP PNG screencasts.
- **Lossless 32-bit RGBA with dirty-rect patches, tiles, and scroll-strip reuse.** The Rust compositor swizzles BGRA to RGBA and wraps frames in DEC 2026 (`present/mod.rs:351-368`). On Ghostty >= 1.2 and kitty, `Presenter::Patched` emits up to 32 z-ordered dirty-rectangle patches per frame from a 96-ID pool (200 MiB terminal budget, idle flattening after 400 ms once 64 patches accumulate), paired with 256 px tiles and 128 px `ScrollTree` cached strips repositioned with `a=p`. On Rex, `Patched` uses scaled tiles and scaled scroll strips instead of dirty-rectangle patches. Other terminals and tmux receive full frames.
- **Rasterised React chrome and agent tooling.** Outer UI chrome runs through React 18 onto the shared Rust canvas. A macOS-only Swift helper uses private `MultitouchSupport.framework` for smooth scrolling and pinch-to-zoom, while Linux uses discrete 120 px wheel ticks. Includes a shared Electron daemon with per-pane control sockets, element picker, local Markdown renderer, `--ssh` SOCKS5 proxy, and pane scripting adapters for 12 terminals.

## Methodology and reproducibility

To keep comparisons clear, performance figures on this page separate four categories:

- **Achieved FPS:** measured output frames flushed to the PTY under a stated workload, resolution, terminal, and machine.
- **Configured ceiling:** a timer, `--fps` flag, or browser frame-rate request, not proof of delivered output.
- **Internal compute ceiling:** `1000 / stage ms`, which excludes unmeasured pipeline stages and terminal writes.
- **Subjective evidence:** perceived responsiveness without timings. Demo videos are excluded because capture and encoding alter frame cadence.

Reproduce Nyala's measurements directly on a host terminal with `just bench-live` (see [Development and Diagnostics](Development-and-Diagnostics)). Measurements count application frames flushed to the PTY rather than terminal display presentation (see [`ARCHITECTURE.md`](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md#performance-envelope)). Fair cross-project comparisons require one machine, one terminal build, matching window sizes and pixel surfaces, direct terminal runs (never comparing a multiplexer run with a direct one), and explicit disclosure of any downscaling or reduced colour depth.

## Primary source set

Sources not already linked inline above:

- Nyala: [performance envelope](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md#performance-envelope).
- Carbonyl original: [v0.0.3 release](https://github.com/fathyb/carbonyl/releases/tag/v0.0.3), [architecture article](https://fathy.fr/carbonyl), [painter](https://github.com/fathyb/carbonyl/blob/ab80a27/src/output/painter.rs), [render thread](https://github.com/fathyb/carbonyl/blob/ab80a27/src/output/render_thread.rs).
- Carbonyl fork: [repository](https://github.com/jmagly/carbonyl), [tagged alpha](https://github.com/jmagly/carbonyl/releases/tag/v0.2.0-alpha.18), [Sixel](https://github.com/jmagly/carbonyl/blob/74e028ee3800b33eb93bd80d996bef7c9852e375/src/output/sixel.rs), [bridge](https://github.com/jmagly/carbonyl/blob/74e028ee3800b33eb93bd80d996bef7c9852e375/src/browser/bridge.rs).
- Carboxyl: [release candidate](https://github.com/carboxyl-rs/carboxyl/releases/tag/v0.1.0-servo-rc.1), [Servo thread](https://github.com/carboxyl-rs/carboxyl/blob/4cf88581b3e50f109ec504069fdb92e6516f4f31/src/browser/servo/servo_thread.rs), [session](https://github.com/carboxyl-rs/carboxyl/blob/4cf88581b3e50f109ec504069fdb92e6516f4f31/src/browser/servo/session.rs).
- Casty: [README](https://github.com/sanohiro/casty/blob/v1.2.2/README.md), [Kitty source](https://github.com/sanohiro/casty/blob/v1.2.2/lib/kitty.js).
- Brow6el: [README](https://codeberg.org/janantos/brow6el/src/commit/771c650e49136de9dd2c4a686d521191bc2e7edd/README.md), [Sixel renderer](https://codeberg.org/janantos/brow6el/src/commit/771c650e49136de9dd2c4a686d521191bc2e7edd/src/sixel_renderer.cpp).
- Browsh: [README](https://github.com/browsh-org/browsh/blob/499ef386d45cd1e2b5457dd04887c017f77b7e27/README.md), [configuration](https://github.com/browsh-org/browsh/blob/499ef386d45cd1e2b5457dd04887c017f77b7e27/interfacer/src/browsh/config_sample.go#L55-L60), [frame builder](https://github.com/browsh-org/browsh/blob/499ef386d45cd1e2b5457dd04887c017f77b7e27/interfacer/src/browsh/frame_builder.go).
- terminal-browser: [README](https://github.com/zenbu-labs/terminal-browser/blob/60696b7d3322959b1e634794f90f3280d7400d33/README.md), [offscreen capture](https://github.com/zenbu-labs/terminal-browser/blob/60696b7d3322959b1e634794f90f3280d7400d33/pixel/packages/pixel/src/web/offscreen.ts), [frame rate](https://github.com/zenbu-labs/terminal-browser/blob/60696b7d3322959b1e634794f90f3280d7400d33/pixel/packages/pixel/src/web/frame-rate.ts), [Kitty presenter](https://github.com/zenbu-labs/terminal-browser/blob/60696b7d3322959b1e634794f90f3280d7400d33/pixel/engine/crates/pixel-kitty/src/present/mod.rs), [Electron patches](https://github.com/zenbu-labs/terminal-browser/tree/60696b7d3322959b1e634794f90f3280d7400d33/pixel/electron/patches).
- Third-party context: [xkyle.com console browser comparison](https://xkyle.com/Modern-Text-Console-Browsers-in-2023/).
