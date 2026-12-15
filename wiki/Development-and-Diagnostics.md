# Development and Diagnostics

## Development toolchain and workflow

The Nix development shell, Nix package, and `go.mod` use Go 1.26.12 from nixpkgs `go_1_26`, with no override. CI retains `go-version-file: go.mod`.

Enter the pinned environment with `nix develop`, then run `just` to list the available recipes.

The three standard quality commands are `just build`, `just test`, and `just lint`. All three must pass after a code change:

- **`just build`**: writes Go executables to `bin/`, then runs the project-owned `just/project/build.sh`. That script overwrites the stripped root `nyala` binary that `run`, `fps`, `bench-live`, `record`, and `nyala.tape` use.
- **`just test`**: runs full standalone vet, then runs the normal test suite once with console coverage. The managed test command sets `-cover -covermode=atomic` without changing inherited `GOFLAGS` or other commands. Tests do not write a coverage profile, move a temporary report, or print a per-function report.
- **`just lint` and `just lint check`**: check module files, formatting, workflows, lint, and vulnerabilities without changing project files, and print a complexity report. The project-owned `just/project/lint.sh` receives the mode from the project root and checks GoReleaser configuration and Nix. Nix uses `--no-write-lock-file` and can build flake checks without creating a root binary.
- **`just lint correct`**: run explicitly to tidy modules and format source, then run the same checks.

Application, measurement, fixture, release, browser, and diagnostic commands remain available. The three standard quality commands do not replace `just diagnostics`. Live browser tests and focused integration commands remain separate from `just test`.

`just release <version>` creates a local tag through the managed release recipe, then prints the publication instructions. It does not publish the release.

### Linting and Tailor management

Tailor supplies `.golangci.yml` as an unmarked default through ordinary `first-fit` and leaves the existing file unchanged. Customise `.golangci.yml` directly. The default retains Nyala's lint policy and exceptions:

- `govet` and `ineffassign` are explicitly enabled
- `intrange` is enabled
- `modernize` and `gocyclo` remain inactive
- the `G306` exception is retained
- scoped `G101` and `G703` exceptions retain their paths and reasons
- linter and formatter path exclusions remain identical

Tailor manages `just/tailor.just`, the empty compatibility import `just/go.just`, and `nix/go.nix`. Do not edit those generated files directly.

The development shell does not include Tailor. Install Tailor separately from revision `0a18aca70eb4c67a31c6fb2765b35d8f6910bbee` or a later compatible revision. Call `tailor alter`, `tailor baste`, and `tailor measure` directly, without Just wrappers. That revision supplies the three standard quality commands, project scripts, verbose vulnerability reports, and Nix fragment watches. Tailor 0.2.1 and 0.4.0 lack the complete shared tooling. Do not use those versions to regenerate these files.

### direnv configuration

The `.envrc` file watches `nix/`, `nix/hooks/`, and their Nix files before `use flake`. It retains manual reload. Review changes before normal direnv approval and an explicit reload.

## Diagnostics

```bash
just diagnostics
```

`just diagnostics` runs the browser-free image-quality harness, independent Block, Kitty, iTerm2, and Sixel protocol checks, and Chromium-fed corpus placement, paint, and scroll checks. It writes gitignored evidence to `testdata/diagnostics/` and exits non-zero when a required leg fails.

> [!TIP]
> `just diagnostics` is the single correctness gate. The five `*-interop` recipes below are development selectors for working on one leg. They do not replace it.

### Interop selectors

| Recipe | What it checks |
|---|---|
| `just block-interop` | Two frames through the production Block compose and live cell-diff encoder. An independent VT emulator decodes the CUP, SGR, and UTF-8 byte stream, then its final cell model is compared with the grid the compose seam returned. |
| `just kitty-interop` | PNG and RGB frames through the production viewer and Kitty encoder, read back by an offline terminal model: control fields, 4096-byte chunk ordering and continuation, base64 reconstruction, PNG and zlib decoding, dimensions, exact pixels, double-buffer image IDs, and replacement deletes. |
| `just iterm2-interop` | PNG and JPEG q90 frames through the production viewer and iTerm2 OSC 1337 encoder, read back by an offline terminal model: cursor re-anchoring, inline image parameters, BEL termination, strict base64 reconstruction, exact payload passthrough, decoded pixels, multi-frame replacement, and bottom bar preservation. |
| `just sixel-interop` | Nyala's complete production DCS output decoded by both go-sixel and libsixel's `sixel2png`, compared on dimensions and pixels. The flake exposes this gate for every supported system. Libsixel is a test tool only, not part of Nyala's package or runtime closure. |
| `just cdp-interop` | Representative local HTML fixtures loaded in Chromium. Settled production frames go through Block, Kitty, iTerm2, and Sixel, and the independently decoded terminal output is checked. Evidence lands in `testdata/diagnostics/cdp-interop/`. No timing assertions. |

### Live host-terminal benchmarking

```bash
just bench-live [workload] [flags...]
just bench-live-mango-rules
```

`just bench-live` runs the production `./nyala` binary directly on an interactive host terminal with `NYALA_FPS_TIMING=1` and `NYALA_DEBUG_TIMING=1` (no PTY proxy). Passing `backend=all` runs the full suite for the current OS. On Linux, it launches `kitty`, `ghostty`, and `alacritty` across `1280x720`, `1920x1200`, `2560x1440`, and `3440x1440` (`kitty` and `block` uncapped, `sixel` at the default 60 fps cap). On macOS, it launches and sizes `iTerm2`, `Ghostty`, and `Alacritty` across `1280x720` and `1920x1200` (`iterm2`, `block`, and `sixel` on iTerm2 plus `kitty` on `3.7.3+`, `kitty` and `block` on Ghostty, and `block` and `sixel` on Alacritty, with `kitty`, `block`, and `iterm2` uncapped and `sixel` at the default 60 fps cap). Run `just bench-live-mango-rules` to print matching MangoWM 0.18 `window_rule` lines. Pass `terminals=current` to measure inside the active terminal. Each run probes `cols x rows`, cell pixels, pixel surface, and `XTVERSION`, waits for the first emitted frame, measures for a fixed duration (default `30s`), exits cleanly via `SIGUSR1`, and writes timestamped JSON and Markdown summaries (plus a combined suite table) to gitignored `testdata/benchmarks/`. `workload` defaults to `aquarium` (`https://webglsamples.org/aquarium/aquarium.html`), or takes any URL or local HTML path.

### Physical terminal caveat

None of these checks replace a physical terminal. They check Nyala's byte stream and repaint state without a TTY, so they say nothing about a terminal's font choice, glyph metrics, ambiguous-width policy, colour profile, inter-row bleed, escape passthrough, image anchoring, alpha blending, or repaint timing. `just kmscon-testcard` and live terminal runs cover those.

Nyala has no general recording mode or diagnostic bundle format. See [docs/ARCHITECTURE.md](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md) for why each gate is drawn where it is.
