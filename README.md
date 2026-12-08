<!-- tailor:social-header:start -->
<p align="center">
  <a href="https://nyala.wimpys.world"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/hero-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/hero-light.svg" alt="Nyala"></picture></a>
</p>
<!-- tailor:social-header:end -->

<!-- tailor:social-links:start -->
<p align="center">
  <a href="https://bsky.app/profile/wimpys.world"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-bluesky-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-bluesky-light.svg" alt="Bluesky"></picture></a>
  <a href="https://wimpysworld.social/@martin"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-mastodon-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-mastodon-light.svg" alt="Mastodon"></picture></a>
  <a href="https://linkedin.com/in/martinwimpress"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-linkedin-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/link-linkedin-light.svg" alt="LinkedIn"></picture></a>
</p>
<!-- tailor:social-links:end -->

<!-- tailor:social-community:start -->
<p align="center">
  <a href="https://discord.com/invite/vUsydfP"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/community-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/community-light.svg" alt="Discord community"></picture></a>
</p>
<!-- tailor:social-community:end -->

Nyala renders real web pages, HTML5, CSS, and JavaScript, in your terminal. It drives headless Chromium over the Chrome DevTools Protocol and composites a crisp Unicode text layer over a block bitmap, so text stays sharp instead of fuzzy. It runs wherever a TTY runs, down to a bare Linux console under [KMSCON](https://github.com/kmscon/kmscon), with no display server.

> [!IMPORTANT]
> **Young, but it works.** `nyala <url>` drives headless Chromium, streams a live screencast over the Chrome DevTools Protocol, and renders through Kitty, iTerm2, Sixel, or Block with the crisp text overlay. Expect rough edges and breaking changes before 1.0.

## Features

- **Real Chromium in the terminal**: drives headless Chromium over the Chrome DevTools Protocol to render HTML5, CSS, and JavaScript, down to a bare Linux console under KMSCON with no display server.
- **Four rendering backends**: auto-selects Kitty graphics (shared-memory RGBA or direct PNG), iTerm2 inline images (`OSC 1337 File=`), Sixel graphics, or Block Unicode glyphs (sextant 2x3 and quadrant 2x2), with live switching via <kbd>Alt</kbd>+<kbd>R</kbd>.
- **Crisp DOM text overlay**: composites real terminal characters over the Block bitmap so text stays sharp instead of fuzzy.
- **Scene-fitted 240-colour palettes**: adaptive `256` and `grey` Block modes fit 240 palette entries (`OSC 4` indexes 16..255) per frame and fall back automatically from `truecolor` under sustained terminal write pressure.
- **Mouse, find, tabs, and clipboard**: pointer hover, wheel scroll, drag selection, <kbd>Ctrl</kbd>+<kbd>F</kbd> search, in-Nyala CDP tabs (plus optional `--mux-tabs` hand-off), 1 MiB bracketed paste, and `OSC 52` copy (<kbd>Alt</kbd>+<kbd>W</kbd>).
- **Persistent profiles, SSH proxy, and remote attach**: keeps cookies and logins per browser family, supports `--private` disposable sessions, tunnels remote hosts through `--ssh`, lists live targets via `nyala targets`, and attaches over `--remote-debugging-url`.
- **Terminal and multiplexer detection**: works across Kitty, Ghostty, iTerm2, Warp, WezTerm, Contour, Alacritty, Foot, Rio, and mlterm, plus tmux, zellij, GNU screen, and Herdr.

<!-- tailor:social-stats:start -->
<p align="center">
  <a href="https://github.com/wimpysworld/nyala/pulse"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/stats-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/stats-light.svg" alt="Nyala statistics"></picture></a>
</p>
<!-- tailor:social-stats:end -->

## Install

First-party signed package repositories are published for Linux, macOS, and Windows through [wimpys.world](https://wimpys.world/). Choose your platform below for setup instructions and automatic updates.

<!-- tailor:social-packages:start -->
<p align="center">
  <a href="https://apt.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-apt-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-apt-light.svg" alt="Debian and Ubuntu"></picture></a>
  <a href="https://rpm.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-rpm-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-rpm-light.svg" alt="Fedora and openSUSE"></picture></a>
  <a href="https://pkg.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-pkg-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-pkg-light.svg" alt="Arch Linux"></picture></a>
  <a href="https://apk.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-apk-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-apk-light.svg" alt="Alpine Linux"></picture></a>
  <br>
  <a href="https://brew.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-brew-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-brew-light.svg" alt="macOS (Homebrew)"></picture></a>
  <a href="https://scoop.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-scoop-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-scoop-light.svg" alt="Windows (Scoop)"></picture></a>
  <a href="https://nix.wimpys.world/#nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-nix-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/pkg-nix-light.svg" alt="Nix and NixOS"></picture></a>
</p>
<!-- tailor:social-packages:end -->

<details>
<summary><strong>Any platform (<code>bin</code>)</strong> - install and update the release binary directly</summary>

[bin](https://github.com/marcosnils/bin) installs and updates the release binary:

```shell
bin install github.com/wimpysworld/nyala
```

</details>

<details>
<summary><strong>Container (GHCR)</strong> - run <code>ghcr.io/wimpysworld/nyala</code></summary>

```shell
docker run --rm ghcr.io/wimpysworld/nyala --version
```

</details>

<details>
<summary><strong>GitHub Actions</strong> - use <code>wimpysworld/nyala</code> in a workflow</summary>

```yaml
- uses: wimpysworld/nyala@v0
```

</details>

<!-- tailor:social-sponsors:start -->
<p align="center">
  <a href="https://github.com/sponsors/flexiondotorg"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/sponsors-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/sponsors-light.svg" alt="Nyala sponsors"></picture></a>
</p>
<!-- tailor:social-sponsors:end -->

> [!TIP]
> The Nix package ships its own Chromium, so there is nothing else to install. Every other install method needs a Chromium on your system.

## Quick start

Open a page or start a disposable session:

```bash
nyala example.com
nyala --private example.com
```

A bare host gains an `https://` scheme, and mouse clicks, wheel scrolling, dragging, and hover work out of the box.

<!-- tailor:social-demo:start -->
<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/demo-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/demo-light.svg" alt="Nyala demo"></picture>
</p>
<!-- tailor:social-demo:end -->

| Binding | Action |
|---|---|
| <kbd>Ctrl</kbd>+<kbd>L</kbd> | Edit the URL |
| <kbd>Ctrl</kbd>+<kbd>F</kbd> | Find on the page |
| <kbd>Alt</kbd>+<kbd>W</kbd> | Copy the page selection to the clipboard |
| <kbd>Alt</kbd>+<kbd>R</kbd> | Cycle the rendering backend |
| <kbd>Alt</kbd>+<kbd>Left</kbd> / <kbd>Alt</kbd>+<kbd>Right</kbd> | Go back or forward |
| <kbd>Ctrl</kbd>+<kbd>Q</kbd> | Quit |

Read the Wiki for full flags and shortcuts in [CLI and Keys](https://github.com/wimpysworld/nyala/wiki/CLI-and-Keys), persistent browser state in [Profiles and Browsers](https://github.com/wimpysworld/nyala/wiki/Profiles-and-Browsers), and SSH attach or proxies in [Remote Chromium and Proxies](https://github.com/wimpysworld/nyala/wiki/Remote-Chromium-and-Proxies).

## Rendering

Nyala detects your terminal and picks the highest-fidelity backend it supports (Kitty, then iTerm2, then Sixel, then Block), and you can cycle supported backends with <kbd>Alt</kbd>+<kbd>R</kbd> or by clicking the bottom bar.

| Backend | Protocol | Fidelity | Notes |
|---|---|---|---|
| **Block** | None, plain Unicode glyphs | Universal floor | Any TTY, including a bare Linux console. Two schemes: sextant (2x3) and quadrant (2x2, the fallback). Colour modes range from truecolour to greyscale. |
| **Sixel** | Sixel graphics | Higher | Full 256-colour bitmap output with a temporally stable adaptive palette, motion write-pressure adaptation, and sharp idle settle. |
| **iTerm2** | `OSC 1337 File=` inline images | High | Direct verbatim passthrough of Chromium's JPEG q90 (default) or lossless PNG (`--iterm2-format`) on iTerm2, Warp, WezTerm, Konsole, VS Code, and mintty. |
| **Kitty** | Kitty graphics | Highest | Two transports. Shared memory, probed at startup: decoded raw RGBA handed over POSIX shared memory. Direct fallback: Chromium's PNG passed straight to Kitty framing, no decode, no re-encode. |

<details>
<summary><b>Block</b>, Unicode glyphs on any TTY</summary>

![Nyala rendering with the Block backend](assets/01-nyala-block.png)

</details>

<details>
<summary><b>Sixel</b>, a bitmap where the terminal speaks it</summary>

![Nyala rendering with the Sixel backend](assets/02-nyala-sixel.png)

</details>

<details>
<summary><b>Kitty</b>, full pixels over shared memory</summary>

![Nyala rendering with the Kitty backend](assets/03-nyala-kitty.png)

</details>

On the WebGL Aquarium benchmark (`just bench-live backend=all` on `linux/amd64`, Chromium 158, 30 s per run), Block and Kitty graphics track Chromium's full capture rate from `100 fps` at `1280x720` down to `62` to `65 fps` at `3440x1440` ultrawide, rendering the full terminal surface at native `1.0x` resolution. Sixel stays capped at 60 fps because terminal parsing sets its ceiling: it holds `60.0 fps` at native `1.0x` on `1280x720` and uses bounded motion adaptation (full 256-colour palette, sharp `1.0x` idle settle) on larger surfaces.

| Window | Block (kitty 0.49.1, uncapped) | Kitty SHM (kitty 0.49.1 / Ghostty 1.3.1, uncapped) | Sixel (Alacritty, 60 fps cap) |
|---|---|---|---|
| `1280x720` | 100.8 fps | 100.3 / 100.1 fps | 60.0 fps (native `1.0x`) |
| `1920x1200` | 99.5 fps | 98.2 / 99.2 fps | 35.8 fps (motion-adapted up to `1.5x`) |
| `2560x1440` | 83.0 fps | 79.3 / 79.3 fps | 34.7 fps (motion-adapted up to `2x`) |
| `3440x1440` | 64.8 fps | 62.2 / 62.9 fps | 28.0 fps (motion-adapted up to `2x`) |

On Apple Silicon macOS (`darwin/arm64`, Apple M2 Pro, 30 s per run at `1280x720` / `1920x1200`), Ghostty 1.4.0 reaches `99.2` / `95.5 fps` on Block and `97.1` / `94.4 fps` on Kitty SHM. Alacritty reaches `95.8` / `92.9 fps` on Block and `50.2` / `38.9 fps` on Sixel. iTerm2 3.6.10 reaches `62.5` / `23.0 fps` on Block, `41.9` / `30.9 fps` on Sixel, and `22.6` / `11.4 fps` on paced `OSC 1337` (`iTerm2 3.7` measurements pending).

Read the Wiki for [Block and Colour Modes](https://github.com/wimpysworld/nyala/wiki/Block-and-Colour-Modes), [Terminal Compatibility](https://github.com/wimpysworld/nyala/wiki/Terminal-Compatibility), and [Benchmarks and Comparison](https://github.com/wimpysworld/nyala/wiki/Benchmarks-and-Comparison).

## Why Nyala?

Agentic development is moving to a terminal-first workflow. I started using [herdr](https://herdr.dev/) to organise my projects into "spaces", each with tabs for a coding agent, [lazygit](https://github.com/jesseduffield/lazygit) and [hunk](https://www.hunk.dev/), [gh dash](https://gh-dash.dev), the [fresh editor](https://getfresh.dev/), and [frogmouth](https://github.com/Textualize/frogmouth). Each space puts all my project tooling and reference at my fingertips, with one exception: a browser for project research and reference. So I made Nyala to fill that gap, taking inspiration from [browsh](https://www.brow.sh) and [carbonyl](https://github.com/fathyb/carbonyl). herdr is my preferred multiplexer for its agent integration, but [tmux](https://github.com/tmux/tmux) and [zellij](https://zellij.dev) are wildly popular, and agent-aware plugins will surely follow for both, so Nyala supports them too.

A nyala is a browsing antelope. Yes, that kind of browsing. It makes a fine mascot.

How the project got here, decision by decision, is written up in [Evolution](https://github.com/wimpysworld/nyala/wiki/Evolution).

## Documentation

| Guide | Topic |
|---|---|
| [CLI and Keys](https://github.com/wimpysworld/nyala/wiki/CLI-and-Keys) | Flags, keyboard shortcuts, paste, selection, and find |
| [Profiles and Browsers](https://github.com/wimpysworld/nyala/wiki/Profiles-and-Browsers) | Browser discovery, persistent profiles, and private sessions |
| [Remote Chromium and Proxies](https://github.com/wimpysworld/nyala/wiki/Remote-Chromium-and-Proxies) | Attaching over SSH tunnels and configuring HTTP proxies |
| [Block and Colour Modes](https://github.com/wimpysworld/nyala/wiki/Block-and-Colour-Modes) | Sextant and quadrant glyphs, adaptive 240-colour palettes, and fallback |
| [Terminal Compatibility](https://github.com/wimpysworld/nyala/wiki/Terminal-Compatibility) | Tested terminals, multiplexers, and experimental Kitty in tmux |
| [Benchmarks and Comparison](https://github.com/wimpysworld/nyala/wiki/Benchmarks-and-Comparison) | Throughput measurements and comparisons with other terminal browsers |
| [Evolution](https://github.com/wimpysworld/nyala/wiki/Evolution) | Project history and major design decisions |
| [Development and Diagnostics](https://github.com/wimpysworld/nyala/wiki/Development-and-Diagnostics) | Nix shell, `just` recipes, quality gates, and interop diagnostics |
| [Architecture](docs/ARCHITECTURE.md) | Versioned engineering design record in this repository |

## Development

Enter the pinned Nix environment with `nix develop`, then run `just build`, `just test`, and `just lint` after any code change. Run `just diagnostics` as the full correctness gate across the image harness, protocol checks, and Chromium corpus.

See [Development and Diagnostics](https://github.com/wimpysworld/nyala/wiki/Development-and-Diagnostics) for the full toolchain guide, [CONTRIBUTING.md](CONTRIBUTING.md) for contribution guidelines, and [SUPPORT.md](SUPPORT.md) for help.

<!-- tailor:social-stars:start -->
<p align="center">
  <a href="https://github.com/wimpysworld/nyala"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/stars-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/stars-light.svg" alt="Nyala star history"></picture></a>
</p>
<!-- tailor:social-stars:end -->

<!-- tailor:social-contributors:start -->
<p align="center">
  <a href="https://github.com/wimpysworld/nyala/graphs/contributors"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/contributors-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/contributors-light.svg" alt="Nyala contributors"></picture></a>
</p>
<!-- tailor:social-contributors:end -->

<!-- tailor:social-footer:start -->
<p align="center">
  <a href="https://tailor.wimpys.world"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/footer-dark.svg"><img src="https://raw.githubusercontent.com/wimpysworld/nyala/social-assets/footer-light.svg" alt="Fitted by Tailor"></picture></a>
</p>
<!-- tailor:social-footer:end -->
