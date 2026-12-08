# Nyala Wiki

Nyala drives headless Chromium over the Chrome DevTools Protocol (CDP) to render real HTML5, CSS, and JavaScript in your terminal. It draws full pixels through Kitty, iTerm2, and Sixel graphics, or composites a crisp Unicode text layer over a Block bitmap so text stays sharp on any TTY. For installation and a quick overview, see the [Nyala README](https://github.com/wimpysworld/nyala#readme) or visit [nyala.wimpys.world](https://nyala.wimpys.world).

## Using Nyala

- [CLI and Keys](CLI-and-Keys): flags, keyboard shortcuts, mouse controls, paste, selection, and find.
- [Profiles and Browsers](Profiles-and-Browsers): automatic browser discovery, persistent profiles, and disposable private sessions.
- [Remote Chromium and Proxies](Remote-Chromium-and-Proxies): attaching to Chrome over SSH tunnels and routing through HTTP proxies.

## Rendering and terminals

- [Block and Colour Modes](Block-and-Colour-Modes): sextant and quadrant glyphs, adaptive 240-colour palettes, and automatic write-pressure fallback.
- [Terminal Compatibility](Terminal-Compatibility): tested terminals, multiplexers, and experimental Kitty graphics in tmux.

## Benchmarks and history

- [Benchmarks and Comparison](Benchmarks-and-Comparison): WebGL Aquarium throughput measurements and comparisons with other terminal browsers.
- [Evolution](Evolution): project history and the engineering decisions behind Nyala.

## Contributing and engineering

- [Development and Diagnostics](Development-and-Diagnostics): Nix development shell, `just` recipes, quality gates, and interop diagnostics.
- [Architecture](https://github.com/wimpysworld/nyala/blob/main/docs/ARCHITECTURE.md): versioned engineering design record in the main repository.
