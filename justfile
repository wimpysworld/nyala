import 'just/loader.just'

backend := ""
cell := ""

# List available recipes
default:
    @just --list

# Build and run Nyala
[positional-arguments]
run url="https://wimpys.world" *flags: build
    #!/usr/bin/env bash
    set -euo pipefail

    backend={{ quote(backend) }}
    cell={{ quote(cell) }}
    url="$1"
    shift

    flags=()
    for arg in "$@"; do
        case "$arg" in
            capture=*|scroll=*|settle=*|frames=*)
                printf '%s\n' "just run: obsolete recording argument '$arg' is not supported; use just diagnostics" >&2
                exit 2
                ;;
            backend=*)
                backend="${arg#backend=}"
                ;;
            cell=*)
                cell="${arg#cell=}"
                ;;
            *)
                flags+=("$arg")
                ;;
        esac
    done

    if [ "${FENCE_SANDBOX:-0}" = "1" ] \
        && [ "${FENCE_DEBUG_CHROMIUM_NO_SANDBOX:-0}" != "1" ] \
        && [ "${NYALA_DEBUG_CHROMIUM_NO_SANDBOX:-0}" != "1" ]; then
        export FENCE_DEBUG_CHROMIUM_NO_SANDBOX=1
        printf '%s\n' 'FENCE_SANDBOX=1 detected, setting FENCE_DEBUG_CHROMIUM_NO_SANDBOX=1 for this run.' >&2
    fi

    args=()
    args+=("$url")
    if [ -n "$backend" ]; then
        args+=("--backend=$backend")
    fi
    args+=("${flags[@]}")

    cmd=(./nyala "${args[@]}")
    # cell overrides the terminal cell pixel size (NYALA_CELL_PX="WxH"). It is a
    # diagnostic and harness knob, so a headless
    # pty run can pin a real terminal's cell size to reproduce device quantisation.
    if [ -n "$cell" ]; then
        cmd=(env "NYALA_CELL_PX=$cell" "${cmd[@]}")
    fi

    if [ -t 0 ] && [ -t 1 ]; then
        "${cmd[@]}"
    else
        # No TTY (headless or fenced): wrap in script to allocate a pty so the
        # viewer has a terminal. A synthetic pty has no emulator, so graphics
        # backend probes fall back to block. stty fixes a deterministic grid
        # while still honouring caller-exported LINES/COLUMNS.
        if [ -z "$(command -v script)" ]; then
            printf '%s\n' 'script (util-linux) not found; needed for headless run' >&2
            exit 1
        fi
        wrapped="stty rows \"\${LINES:-40}\" cols \"\${COLUMNS:-120}\"; "
        for word in "${cmd[@]}"; do
            wrapped+="$(printf '%q ' "$word")"
        done
        # script runs the wrapped command via $SHELL. The wrapped string is POSIX
        # sh syntax (${LINES:-40} and %q quoting), so force a POSIX shell rather
        # than the caller's login shell, which may be fish and cannot parse it.
        SHELL=/bin/sh script -qec "$wrapped" /dev/null
    fi

# Run Nyala with load-path timing. Interactive tty streams and writes the stderr
# timing to NYALA_TIMING_FILE (default nyala-timings.log). Headless use fails
# because load timing is an interactive instrument.
[positional-arguments]
debug-run url="https://wimpys.world" *flags:
    #!/usr/bin/env bash
    set -euo pipefail

    if ! { [ -t 0 ] && [ -t 1 ]; }; then
        printf '%s\n' 'just debug-run: needs an interactive terminal; use just cdp-interop for headless load-path health.' >&2
        exit 1
    fi
    {
        # Interactive tty: NYALA_DEBUG_TIMING makes the engine print one stderr line
        # per load milestone; just run forwards the ambient env to nyala. The viewer
        # draws to the tty (fd 0), so redirecting stderr (fd 2) captures the timings
        # without touching the TUI. Quit nyala to end the run.
        out="${NYALA_TIMING_FILE:-nyala-timings.log}"
        rc=0
        NYALA_DEBUG_TIMING=1 just run "$@" 2>"$out" || rc=$?
        printf '\nload timings (%s):\n' "$out" >&2
        grep '^nyala timing:' "$out" >&2 || printf '  none captured\n' >&2
        exit "$rc"
    }

# Run Nyala with the live FPS meter. Sets NYALA_FPS_TIMING so the viewer draws a
# ~1 Hz fps badge over the page and prints a summary line to stdout on quit. It
# forwards the same url and flags as just run (backend=, cell=, --browser, ...).
# Interactive tty only: the meter measures the on-screen render, so a headless run
# has nothing to draw. Quit nyala to end the run and print the summary.
[positional-arguments]
fps url="https://wimpys.world" *flags:
    #!/usr/bin/env bash
    set -euo pipefail

    url="$1"
    shift
    if [[ "$url" == url=* ]]; then
        url="${url#url=}"
    fi

    if ! { [ -t 0 ] && [ -t 1 ]; }; then
        printf 'just fps: needs an interactive terminal; the live meter measures the on-screen render.\n' >&2
        exit 1
    fi
    NYALA_FPS_TIMING=1 just run "$url" "$@"

# Run a fixed-duration live host-terminal benchmark with no PTY proxy and save
# JSON and Markdown reports to testdata/benchmarks/. On Linux, backend=all runs
# the full 24-run suite (kitty uncapped on kitty+ghostty, block uncapped on
# kitty+ghostty+alacritty, sixel capped on alacritty) across 1280x720, 1920x1200,
# 2560x1440, and 3440x1440 using Wayland app_ids (nyala.bench.rWxH) so MangoWM
# window rules can float and size them cleanly. On macOS, backend=all runs the
# active terminal's graphics backend plus block uncapped in the current window.
[positional-arguments]
bench-live workload="aquarium" *flags: build
    #!/usr/bin/env bash
    set -euo pipefail

    workload="aquarium"
    args=("$@")
    if [ "${#args[@]}" -gt 0 ]; then
        first="${args[0]}"
        case "$first" in
            workload=*)
                workload="${first#workload=}"
                args=("${args[@]:1}")
                ;;
            backend=*|duration=*|out=*|label=*|terminals=*|resolutions=*|cell=*|-*)
                ;;
            *)
                workload="$first"
                args=("${args[@]:1}")
                ;;
        esac
    fi

    duration="30s"
    out_dir="testdata/benchmarks"
    label=""
    terminals="auto"
    resolutions="1280x720,1920x1200,2560x1440,3440x1440"
    cell_override="{{ cell }}"
    nyala_flags=()
    for arg in "${args[@]}"; do
        case "$arg" in
            duration=*) duration="${arg#duration=}" ;;
            out=*) out_dir="${arg#out=}" ;;
            label=*) label="${arg#label=}" ;;
            terminals=*) terminals="${arg#terminals=}" ;;
            resolutions=*) resolutions="${arg#resolutions=}" ;;
            backend=*) nyala_flags+=("--backend=${arg#backend=}") ;;
            cell=*) cell_override="${arg#cell=}" ;;
            *) nyala_flags+=("$arg") ;;
        esac
    done

    cmd=(./bin/bench-live -bin ./nyala -workload "$workload" -duration "$duration" -out-dir "$out_dir" -terminals "$terminals" -resolutions "$resolutions")
    if [ -n "$label" ]; then
        cmd+=(-label "$label")
    fi
    if [ "${#nyala_flags[@]}" -gt 0 ]; then
        cmd+=(-- "${nyala_flags[@]}")
    fi
    if [ -n "$cell_override" ]; then
        NYALA_CELL_PX="$cell_override" "${cmd[@]}"
    else
        "${cmd[@]}"
    fi

# Print MangoWM 0.18 config.conf window_rule lines for just bench-live
[positional-arguments]
bench-live-mango-rules resolutions="1280x720,1920x1200,2560x1440,3440x1440": build
    @./bin/bench-live -print-mango-rules -resolutions "{{ resolutions }}"

# Run every correctness and diagnostic leg, collecting independent failures
diagnostics:
    #!/usr/bin/env bash
    set -uo pipefail
    fail=0
    run_leg() { printf '\n== %s ==\n' "$1"; shift; "$@" || fail=1; }
    run_skip_aware_leg() {
        local name log rc skipped
        name="$1"
        shift
        printf '\n== %s ==\n' "$name"
        if ! log="$(mktemp)"; then
            fail=1
            return 0
        fi
        "$@" -v 2>&1 | tee "$log" | grep -Ev '^=== (RUN|PAUSE|CONT)'
        rc=${PIPESTATUS[0]}
        skipped="$(grep -E '^[[:space:]]*--- SKIP: ' "$log" | sed -E 's/^[[:space:]]*--- SKIP: ([^ ]+).*/\1/' || true)"
        if grep -Eq '\[(no tests to run|no test files)\]$' "$log"; then
            printf '%s: no tests ran; the build tag or the test selector is wrong.\n' "$name" >&2
            rc=1
        fi
        rm -f -- "$log"
        if [ -n "$skipped" ]; then
            printf '%s: these tests skipped, which is not a pass:\n%s\n' "$name" "$skipped" >&2
            rc=1
        fi
        [ "$rc" -eq 0 ] || fail=1
    }
    sixel_found=0
    if command -v sixel2png >/dev/null 2>&1; then sixel_found=1; fi
    run_leg 'browser-free quality' go test -count=1 -tags diagnostics ./internal/harness/
    run_leg 'Block protocol interop' go test -count=1 -tags blockinterop ./internal/viewer/ -run '^TestBlockTerminalRoundTrip'
    run_leg 'Kitty protocol interop' go test -count=1 -tags kittyinterop ./internal/viewer/ -run '^TestKittyTerminalRoundTrip$'
    run_skip_aware_leg 'iTerm2 protocol interop' go test -count=1 -tags iterm2interop ./internal/viewer/ -run '^TestITerm2TerminalRoundTrip$'
    if [ "$sixel_found" -eq 1 ]; then
        run_leg 'Sixel protocol interop' go test -count=1 -tags sixelinterop ./internal/render/sixel/ -run '^TestLibsixelRoundTrip$'
    else
        printf '\n== Sixel protocol interop ==\nSKIP: sixel2png not found\n' >&2
        fail=1
    fi
    run_leg 'CDP-fed correctness' {{ quote(just_executable()) }} --justfile {{ quote(justfile()) }} cdp-interop
    exit "$fail"

# Run the synthetic Block terminal protocol gate
block-interop:
    @go test -count=1 -tags blockinterop ./internal/viewer/ -run '^TestBlockTerminalRoundTrip'

# Run the synthetic Kitty terminal protocol gate
kitty-interop:
    @go test -count=1 -tags kittyinterop ./internal/viewer/ -run '^TestKittyTerminalRoundTrip$'

# Run the synthetic iTerm2 terminal protocol gate
iterm2-interop:
    @go test -count=1 -tags iterm2interop ./internal/viewer/ -run '^TestITerm2TerminalRoundTrip$'

# Run the synthetic Sixel terminal protocol gate
sixel-interop:
    @command -v sixel2png >/dev/null || { echo 'sixel2png not found' >&2; exit 1; }
    @go test -count=1 -tags sixelinterop ./internal/render/sixel/ -run '^TestLibsixelRoundTrip$'

# Run the Chromium-fed renderer correctness matrix
cdp-interop:
    #!/usr/bin/env bash
    set -euo pipefail
    profile_dir=""
    if ! profile_dir="$(mktemp -d)" || [ -z "$profile_dir" ] || [ ! -d "$profile_dir" ]; then
        printf '%s\n' 'just cdp-interop: could not create a disposable Chromium profile' >&2
        exit 1
    fi
    readonly profile_dir
    cleanup_profile() {
        if [ -n "${profile_dir:-}" ] && [ -d "$profile_dir" ]; then
            rm -rf -- "$profile_dir"
        fi
    }
    trap cleanup_profile EXIT
    NYALA_PROFILE="$profile_dir" FENCE_DEBUG_CHROMIUM_NO_SANDBOX="${FENCE_SANDBOX:-0}" \
        go test -count=1 -tags cdpinterop ./internal/viewer/ -run '^TestCDP'

# Regenerate committed golden archives
update-golden:
    @UPDATE_GOLDEN=1 go test -count=1 -tags diagnostics ./internal/harness/ -run 'Test(GoldenTrack|OverlayGoldenTrack)'

# Regenerate overlay artefacts for visual inspection
overlay:
    @OVERLAY_ARTEFACTS=1 go test -count=1 -tags diagnostics ./internal/harness/ -run '^TestOverlayMatcherRoundTrip$'

# Print the KMSCON quadrant test card to the TTY (owner-verified, off CI)
kmscon-testcard:
    @go run ./tools/kmscon-testcard

# Regenerate the committed testdata/overlay/*.runs fixtures
genruns:
    @go run ./tools/genruns

# Rebuild the test page PNGs from the committed PDFs at 150 DPI for reproducibility
regen-fixtures:
    #!/usr/bin/env bash
    set -euo pipefail
    for name in testpage-01-grayscale testpage-02-basic testpage-03-cmyk testpage-04-color; do
        pdftoppm -png -r 150 -singlefile "testdata/${name}.pdf" "testdata/${name}"
    done

# Build a local snapshot release
release-snapshot:
    @goreleaser release --snapshot --clean --skip=sign

# Run the live engine integration test (needs Chromium; off CI, not in `test`)
live:
    #!/usr/bin/env bash
    set -uo pipefail

    profile_dir=""
    if ! profile_dir="$(mktemp -d)" || [ -z "$profile_dir" ] || [ ! -d "$profile_dir" ]; then
        printf '%s\n' 'just live: could not create a disposable Chromium profile' >&2
        exit 1
    fi
    readonly profile_dir
    cleanup() {
        if [ -n "${log:-}" ]; then
            rm -f -- "$log"
        fi
        if [ -n "${profile_dir:-}" ] && [ -d "$profile_dir" ]; then
            rm -rf -- "$profile_dir"
        fi
    }
    trap cleanup EXIT

    log="$(mktemp)"
    # -v is what makes a skip visible at all: go test prints nothing for a skipped
    # test without it. The === RUN lines are dropped again for readability.
    NYALA_PROFILE="$profile_dir" FENCE_DEBUG_CHROMIUM_NO_SANDBOX="${FENCE_SANDBOX:-0}" \
        go test -count=1 -tags live ./internal/engine/ -v 2>&1 \
        | tee "$log" | grep -Ev '^=== (RUN|PAUSE|CONT)'
    rc=${PIPESTATUS[0]}

    # No platform skips are expected on Linux or macOS. Browser discovery uses
    # the engine resolver; a missing browser skips tests and must fail this gate.
    # A legitimate new platform skip needs an explicit exception right here.
    skipped="$(grep -E '^[[:space:]]*--- SKIP: ' "$log" | sed -E 's/^[[:space:]]*--- SKIP: ([^ ]+).*/\1/' || true)"
    if [ -n "$skipped" ]; then
        printf '\njust live: these tests skipped, which is not a pass:\n%s\n' "$skipped" >&2
        rc=1
    fi
    passed="$(grep -cE '^[[:space:]]*--- PASS: ' "$log" || true)"
    if [ "$passed" -eq 0 ]; then
        printf '\njust live: no test passed; the live build tag or the package selector is wrong.\n' >&2
        rc=1
    fi
    printf '\njust live: %s tests passed, %s skipped.\n' "$passed" "$(printf '%s' "$skipped" | grep -c . || true)"
    exit "$rc"

# Measure internal renderer-to-terminal-byte costs from production CDP frames.
internal-render-metrics:
    #!/usr/bin/env bash
    set -euo pipefail
    profile_dir=""
    if ! profile_dir="$(mktemp -d)" || [ -z "$profile_dir" ] || [ ! -d "$profile_dir" ]; then
        printf '%s\n' 'just internal-render-metrics: could not create a disposable Chromium profile' >&2
        exit 1
    fi
    readonly profile_dir
    cleanup_profile() {
        if [ -n "${profile_dir:-}" ] && [ -d "$profile_dir" ]; then
            rm -rf -- "$profile_dir"
        fi
    }
    trap cleanup_profile EXIT
    # The fenced Chromium wrapper owns its no-sandbox diagnostic switch.
    NYALA_PROFILE="$profile_dir" FENCE_DEBUG_CHROMIUM_NO_SANDBOX="${FENCE_SANDBOX:-0}" \
        NYALA_INTERNAL_RENDER_METRICS=1 go test -tags live -run '^TestInternalRenderingMetrics$' -v -count=1 ./internal/viewer/

# Compare Sixel palette implementations on the committed still-image matrix.
palette-bench:
    #!/usr/bin/env bash
    set -euo pipefail
    for run in 0 1 2 3 4 5; do
        NYALA_PALETTE_BENCH=1 NYALA_PALETTE_BENCH_RUN="$run" \
            go test -run '^TestPaletteBenchmark$' -v -count=1 ./internal/render/sixel/
    done
    NYALA_PALETTE_BENCH=1 \
        go test -run '^TestPaletteShimmerBenchmark$' -v -count=1 ./internal/render/sixel/

# Interactive tty only: run it inside a Kitty graphics terminal. Frames per
# variant come from NYALA_KITTY_BENCH_FRAMES (default 30).
# Benchmark Kitty transports (t=d, t=f, t=s; PNG and raw) in ms/frame on the live terminal.
kitty-transport-bench:
    #!/usr/bin/env bash
    set -euo pipefail
    if ! { [ -t 0 ] && [ -t 1 ]; }; then
        printf 'just kitty-transport-bench: needs an interactive terminal; the benchmark times writes to the live terminal.\n' >&2
        exit 1
    fi
    NYALA_KITTY_BENCH=1 go test -tags kittybench -run '^TestKittyTransportBenchmark$' -v -count=1 ./internal/viewer/

# Record the demo MP4, poster PNG, and README GIF from nyala.tape using ntrecord.
record: build
    #!/usr/bin/env bash
    set -euo pipefail

    for tool in ntrecord ffmpeg gifski; do
        command -v "$tool" >/dev/null || {
            printf "just record: %s not found; enter the Nix shell with 'nix develop'\n" "$tool" >&2
            exit 1
        }
    done

    if [ "${FENCE_SANDBOX:-0}" = "1" ] \
        && [ "${FENCE_DEBUG_CHROMIUM_NO_SANDBOX:-0}" != "1" ] \
        && [ "${NYALA_DEBUG_CHROMIUM_NO_SANDBOX:-0}" != "1" ]; then
        export FENCE_DEBUG_CHROMIUM_NO_SANDBOX=1
        printf '%s\n' 'FENCE_SANDBOX=1 detected, setting FENCE_DEBUG_CHROMIUM_NO_SANDBOX=1 for this run.' >&2
    fi

    tmp_dir="$(mktemp -d)"
    cleanup() {
        if [ -n "${tmp_dir:-}" ] && [ -d "$tmp_dir" ]; then
            rm -rf -- "$tmp_dir"
        fi
    }
    trap cleanup EXIT

    mkdir -p assets pages/images

    # The tape runs ./nyala, so it records the binary just built in this worktree.
    ntrecord nyala.tape

    # Remux MP4 in place with faststart so browsers begin playback immediately.
    ffmpeg -y -v error -i pages/images/nyala.mp4 -c copy -movflags +faststart "$tmp_dir/nyala.mp4"
    mv "$tmp_dir/nyala.mp4" pages/images/nyala.mp4

    # Extract a clean early Kitty frame as the video poster.
    ffmpeg -y -v error -ss 0.5 -i pages/images/nyala.mp4 -frames:v 1 -update 1 pages/images/nyala-poster.png

    # Encode a high-quality README GIF comfortably under GitHub's 10 MB limit.
    ffmpeg -y -v error -i pages/images/nyala.mp4 -vf "fps=12,scale=960:-1:flags=lanczos" "$tmp_dir/frame%04d.png"
    gifski --fps 12 --width 960 --quality 75 --quiet --output assets/nyala.gif "$tmp_dir"/frame*.png
