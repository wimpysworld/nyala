# CLI and Keys

Open a page from the terminal:

```bash
nyala example.com
```

Nyala accepts one URL or local file path argument and rejects multiple arguments. An existing local path (`./report.html`, `~/index.html`, an absolute path, or an existing relative path) resolves to a percent-escaped `file://` URL. Otherwise, a bare host or `host:port` gains an `https://` scheme. Nyala accepts only the `http`, `https`, and `file` schemes and rejects other explicit or opaque schemes such as `mailto:`, `javascript:`, or `data:`.

Nyala launches headless Chromium, streams the live page, and renders it to the terminal. On Unix, when `stdin` is not a read-write terminal, Nyala opens `/dev/tty` instead. On Windows, Nyala uses `stdin` when it is attached to a console. When no controlling terminal is available, Nyala exits with a non-zero status before launching Chromium.

Mouse input works on the page. The wheel scrolls at the pointer, clicks reach the page, and dragging works on sliders, maps, scrollbars, and page text. Pages also see pointer movement, so links highlight under the pointer and hover menus open.

## CLI flags

| Flag | Default | Description |
|---|---|---|
| `<url>` | required (unless `--target` is set) | Page or existing local file to open. Excludes `--target`. |
| `--browser` | auto | Browser executable. Chrome/Chromium takes precedence over Brave, then Microsoft Edge. See [Profiles and Browsers](Profiles-and-Browsers). |
| `--profile` | browser-specific | Persistent browser profile directory. `NYALA_PROFILE` and `XDG_DATA_HOME` can change the default. See [Profiles and Browsers](Profiles-and-Browsers). |
| `--private` | off | Use a disposable browser profile and ignore persistent profile settings. Excludes `--target`. |
| `--ssh` | off | Tunnel traffic through a dynamic SSH SOCKS5 proxy (`host`, `user@host`, or an SSH config alias) so remote `localhost` services load locally. Uses a host-scoped persistent profile by default and excludes `--remote-debugging-url` and `--target`. See [Remote Chromium and Proxies](Remote-Chromium-and-Proxies#dynamic-ssh-socks5-proxy). |
| `--remote-debugging-url` | off | Attach to a running Chromium at `http://host:port` or `ws://host:port/devtools/browser/<id>` instead of launching one. `NYALA_REMOTE_DEBUGGING_URL` sets the same value. Excludes `--browser`, `--profile`, `--private`, `--ssh`, and `--target`. See [Remote Chromium and Proxies](Remote-Chromium-and-Proxies). |
| `--target <id>` | off | Attach to an existing live `page` target ID in the shared persistent profile instead of opening a URL. Accepts 1 to 128 ASCII letters, digits, hyphens, or underscores. Requires no `<url>` and excludes `<url>`, `--private`, `--ssh`, `--remote-debugging-url`, and `nyala targets`. |
| `--mux-tabs` | off | Hand off non-popup new tabs and detached tabs (<kbd>Alt</kbd>+<kbd>D</kbd>) to the host terminal multiplexer (Herdr, tmux, or Zellij) on a shared persistent profile using bare CLI commands with no multiplexer plugins, falling back to in-Nyala tabs when unavailable. `NYALA_MUX_TABS` sets the same flag. Ignored by `nyala targets`. |
| `--backend` | `auto` | Renderer backend: `auto`, `block`, `kitty`, `iterm2`, or `sixel`. `auto` picks the terminal's best supported backend. A named backend sets the starting renderer and fails fast if the terminal cannot run it. |
| `--iterm2-format` | `jpeg` | iTerm2 image format: `jpeg` (quality 90) or `png` (lossless). |
| `--blocks` | `auto` | Block glyph mode: `auto`, `sextant` (2x3), or `quadrant` (2x2). `auto` picks sextant on terminals known to self-draw it, read from a static allow-list of environment variables, and quadrant elsewhere. |
| `--color` | `auto` | Block colour mode: `auto`, `truecolor`, `256`, or `grey`. See [Block and Colour Modes](Block-and-Colour-Modes). |
| `--disable-frame-rate-limit` | off | Disable Chromium's browser frame-rate limit for benchmark testing. Does not control terminal or display synchronisation. |
| `--version` | | Print the version and exit. |

## Live CDP targets

List the live Chrome DevTools Protocol (CDP) browser and page endpoints for a managed persistent profile:

```bash
nyala targets
nyala targets --json
nyala targets --profile /path/to/profile --json
nyala targets --browser brave --json
```

`nyala targets` accepts `--json`, `--profile`, and `--browser`. You can place `--profile` and `--browser` before or after `targets`. Profile resolution matches page launches: explicit `--profile` or `NYALA_PROFILE`, then `$XDG_DATA_HOME/nyala/profile` (or `~/.local/share/nyala/profile`) with `-brave` or `-edge` suffixes selected from `--browser`, `NYALA_BROWSER`, `CHROME_PATH`, or automatic discovery. `nyala targets` rejects `--private`, `--ssh`, and `--target`, and ignores `--mux-tabs` and `NYALA_MUX_TABS`. Pass `--profile` to inspect a host-scoped SSH profile. See [Profiles and Browsers](Profiles-and-Browsers).

Because `targets` is a subcommand, pass `./targets` when opening a local file named `targets` in the current directory.

`nyala targets` is read-only and requires no controlling terminal, so it works in pipes, scripts, and detached shells. It never launches Chromium, creates missing profile directories or files, or holds a blocking profile lock. It still inspects the resolved local persistent profile when `NYALA_REMOTE_DEBUGGING_URL` or `NYALA_MUX_TABS` is set in the environment.

`nyala targets` probes `.nyala.lock` before reading `DevToolsActivePort`, so it ignores any stale `DevToolsActivePort` left by an unclean shutdown. When no live Nyala instance holds the lock, or `DevToolsActivePort` is absent, the command exits with status `0`. Plain-text output prints `No live browser for profile <dir>`, and `--json` emits an empty `browserWebSocketUrl` string with `"targets": []`.

When a managed browser is live, `nyala targets` queries `http://127.0.0.1:<port>/json/list` directly with a 2-second timeout and bypasses proxy environment variables. It lists `page` targets only. Plain-text output prints `Profile`, `Browser`, and each target's `Target`, `Title`, `URL`, and `WS` fields (or `No open page targets.` when none are open).

`--json` prints indented JSON:

```json
{
  "profile": "/home/user/.local/share/nyala/profile",
  "browserWebSocketUrl": "ws://127.0.0.1:9222/devtools/browser/<id>",
  "targets": [
    {
      "id": "<target-id>",
      "title": "Example Domain",
      "url": "https://example.com/",
      "webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/page/<target-id>"
    }
  ]
}
```

| Field | Description |
|---|---|
| `profile` | Resolved persistent profile directory. |
| `browserWebSocketUrl` | CDP WebSocket URL for the browser, or `""` when no managed browser is running. |
| `targets` | Array of open `page` targets (always `[]` when empty). Each entry carries `id`, `title`, `url`, and `webSocketDebuggerUrl`. |

> [!CAUTION]
> Managed Chromium binds its debugging port to loopback `127.0.0.1` only. Any local user or process that can reach `127.0.0.1` gains full control of that profile's browser session, including every open tab, cookie, and saved login. Never forward or expose the port beyond `127.0.0.1`, and treat the profile directory and its live endpoints as sensitive.

## Keys

| Binding | Action |
|---|---|
| Printable keys | Type into the focused page field |
| <kbd>Space</kbd> | Type a space in a focused field, otherwise scroll down |
| <kbd>Backspace</kbd> | Delete backwards in the focused page field |
| <kbd>Del</kbd> | Delete forwards in the focused page field |
| <kbd>Esc</kbd> | Send Escape to the page |
| Paste | Insert the clipboard into the focused page field |
| <kbd>Ctrl</kbd>+<kbd>L</kbd> | Edit the URL in the navigation bar |
| <kbd>Alt</kbd>+<kbd>F</kbd> | Open the navigation bar menu |
| <kbd>Ctrl</kbd>+<kbd>F</kbd> | Find on the page (<kbd>Enter</kbd> searches, <kbd>Down</kbd> / <kbd>Up</kbd> step the matches, <kbd>Esc</kbd> closes) |
| <kbd>Ctrl</kbd>+<kbd>A</kbd> | Select all: the focused field's text, or the whole page when nothing is focused |
| <kbd>Alt</kbd>+<kbd>W</kbd> | Copy the page selection to the terminal clipboard. The bar reports the result |
| <kbd>↑</kbd> <kbd>↓</kbd> <kbd>←</kbd> <kbd>→</kbd> | Move the caret in a focused field, otherwise scroll by one line step |
| <kbd>PgUp</kbd> / <kbd>PgDn</kbd> | Move the caret by one page in a focused field, otherwise scroll by one viewport height |
| <kbd>Home</kbd> | Move the caret to the line start in a focused field, otherwise scroll to top |
| <kbd>End</kbd> | Move the caret to the line end in a focused field, otherwise scroll to bottom |
| <kbd>Tab</kbd> | Focus next page element |
| <kbd>Shift</kbd>+<kbd>Tab</kbd> | Focus previous page element |
| <kbd>Enter</kbd> | Activate focused element |
| <kbd>Alt</kbd>+<kbd>Home</kbd> | Open home page (the URL Nyala was launched with) |
| <kbd>Ctrl</kbd>+<kbd>R</kbd> | Reload page |
| <kbd>F5</kbd> | Reload page |
| <kbd>Alt</kbd>+<kbd>Left</kbd> | Go back |
| <kbd>Alt</kbd>+<kbd>Right</kbd> | Go forward |
| <kbd>Ctrl</kbd>+<kbd>T</kbd> | Open a new blank tab |
| <kbd>Ctrl</kbd>+<kbd>W</kbd> | Close the active tab, or quit cleanly when only one tab remains |
| <kbd>Ctrl</kbd>+<kbd>Tab</kbd> (Kitty keyboard protocol), <kbd>Ctrl</kbd>+<kbd>PgDn</kbd>, or <kbd>Alt</kbd>+<kbd>N</kbd> | Switch to the next tab |
| <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>Tab</kbd> (Kitty keyboard protocol), <kbd>Ctrl</kbd>+<kbd>PgUp</kbd>, or <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>N</kbd> | Switch to the previous tab |
| <kbd>Alt</kbd>+<kbd>D</kbd> | Detach the active tab to the host multiplexer when `--mux-tabs` is active and more than one tab is open |
| <kbd>Ctrl</kbd>+<kbd>Q</kbd> | Quit |
| <kbd>Ctrl</kbd>+<kbd>C</kbd> | Interrupt |
| <kbd>Alt</kbd>+<kbd>R</kbd> | Cycle rendering backend |
| <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>R</kbd> | Cycle rendering backend backwards |
| <kbd>Alt</kbd>+<kbd>B</kbd> | Cycle Block mode: Quadrant -> Sextant (Block backend only) |
| <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>B</kbd> | Cycle Block mode backwards (Block backend only) |
| <kbd>Alt</kbd>+<kbd>C</kbd> | Cycle colour mode: Truecolour -> 256 -> grey (Block backend only) |
| <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd> | Cycle colour mode backwards (Block backend only) |
| <kbd>Alt</kbd>+<kbd>P</kbd> | Toggle between adaptive and static palettes (`256` and `grey` Block modes only) |

## Behaviour notes

- **Navigation-bar modes and Alt bindings**: Every registered Alt binding works in every navigation-bar mode: chrome, URL edit, find, menu, and About. Render changes keep the current mode and repaint its row. <kbd>Alt</kbd>+<kbd>F</kbd> replaces the current mode with the menu. <kbd>Alt</kbd>+<kbd>W</kbd> and the three Alt navigation bindings (<kbd>Alt</kbd>+<kbd>Left</kbd>, <kbd>Alt</kbd>+<kbd>Right</kbd>, <kbd>Alt</kbd>+<kbd>Home</kbd>) close the active mode, and closing find clears its highlights. The tab-cycling bindings (<kbd>Alt</kbd>+<kbd>N</kbd>, <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>N</kbd>, <kbd>Ctrl</kbd>+<kbd>PgDn</kbd>, <kbd>Ctrl</kbd>+<kbd>PgUp</kbd>, <kbd>Ctrl</kbd>+<kbd>Tab</kbd>, and <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>Tab</kbd>) and <kbd>Alt</kbd>+<kbd>D</kbd> also run in every mode, and switching or detaching among multiple tabs closes the active mode without clearing find highlights. The rendering and capability gates in the table still apply.
- **Tabs and bottom-bar indicator**: Press <kbd>Ctrl</kbd>+<kbd>T</kbd> in chrome mode to open a new `about:blank` tab, and <kbd>Ctrl</kbd>+<kbd>W</kbd> to close the active tab. Closing the last tab with <kbd>Ctrl</kbd>+<kbd>W</kbd> exits Nyala cleanly, while <kbd>Ctrl</kbd>+<kbd>W</kbd> inside the URL editor and the find field keeps its readline word-delete action on both legacy and Kitty keyboard-protocol terminals. <kbd>Ctrl</kbd>+<kbd>PgDn</kbd>, <kbd>Ctrl</kbd>+<kbd>PgUp</kbd>, <kbd>Alt</kbd>+<kbd>N</kbd>, and <kbd>Alt</kbd>+<kbd>Shift</kbd>+<kbd>N</kbd> cycle through owned tabs on every terminal, wrapping at both ends. <kbd>Ctrl</kbd>+<kbd>Tab</kbd> and <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>Tab</kbd> also cycle tabs on terminals that speak the Kitty keyboard protocol. When more than one tab is open, the single-row bottom bar displays a `[active/count]` indicator (for example, `[1/2]`) before the backend status group, where left-click cycles next and right-click cycles previous. On a terminal too narrow for the bar chrome, the bar falls back to a URL-only row and omits the indicator. When only one tab is open, the indicator stays hidden, and the `☰` menu shows `New Tab` as its only tab command. When more than one tab is open, the menu also shows `Next Tab`, `Detach Tab` (when `--mux-tabs` hand-off is available), and `Close Tab`.
- **Popups and `target="_blank"` links**: Clicking a `target="_blank"` link or triggering `window.open` adopts the new page as an owned tab and focuses it immediately while preserving `window.opener` for `postMessage` and `window.close()`. When `--mux-tabs` is active on a shared persistent profile inside a supported multiplexer, non-popup new tabs without `window.opener` access are handed off to the host multiplexer instead, while transient `window.open` popups that retain `window.opener` always stay in-Nyala. When a tab closes through <kbd>Ctrl</kbd>+<kbd>W</kbd>, the `☰` menu, or `window.close()`, focus returns to its opener tab if that tab is still open, or otherwise to the nearest remaining tab. Each Nyala instance tracks only its own tabs and popups, so sibling instances sharing a persistent profile stay isolated.
- **Page typing and focus**: Typing goes to the page, so plain `q` does not quit. Use <kbd>Ctrl</kbd>+<kbd>Q</kbd>. Chromium decides what each key does, which is why <kbd>Space</kbd> types in a focused field and scrolls the page otherwise, and why the arrows, <kbd>Home</kbd>, <kbd>End</kbd>, <kbd>PgUp</kbd>, and <kbd>PgDn</kbd> move the caret in a focused field and scroll the page when nothing is focused.
- **Paste**: A paste arrives as one unit, up to 1 MiB, so a pasted newline never submits a form by accident. Inside the URL editor and the find field, the paste lands there instead. When you paste into the page with no field focused, the bar reports that the paste was discarded because Chromium drops it.
- **Selection and clipboard**: Select page text by dragging, double-clicking a word, triple-clicking a line, or pressing <kbd>Ctrl</kbd>+<kbd>A</kbd>. Chromium decides what <kbd>Ctrl</kbd>+<kbd>A</kbd> takes: the focused field's text, or the whole page. Inside the URL editor and the find field, <kbd>Ctrl</kbd>+<kbd>A</kbd> keeps its readline meaning and moves to the line start. Selecting copies nothing. Press <kbd>Alt</kbd>+<kbd>W</kbd> or choose Copy in the `☰` menu to trigger Chromium's native Copy command and send the captured plain text (including selections in custom web text editors, open Shadow DOM controls, and nested iframes) to the terminal clipboard over OSC 52 without touching the host browser clipboard. Nyala refuses selections over 74,994 bytes rather than truncating them, so a silent half-copy cannot happen. <kbd>Shift</kbd>-drag remains your terminal's own selection.
- **Hover**: Hover requires a terminal that reports pointer motion. Some terminals stop reporting motion while their window is unfocused, so hover pauses until you focus the window again. A few older terminals never report pointer motion. Clicks, drags, and the scroll wheel work either way.
- **Copy status bar**: A copy reports itself in the bottom bar with the bytes written, the reason an over-long selection was refused (`Too large to copy: over 74994 bytes`), or `Copy refused by page` when the page cancels copy without supplying plain text. The notice takes the URL region for two seconds and then the URL returns. Nothing is blocked while the notice shows.
- **Find on the page**: Find searches when you press <kbd>Enter</kbd>, not as you type, because each search repaints every match on the page. Matches highlight amber and the current match highlights orange. <kbd>Shift</kbd>+<kbd>Enter</kbd> steps back on a terminal that speaks the Kitty keyboard protocol. <kbd>Down</kbd> and <kbd>Up</kbd> step matches on every terminal.
- **Home navigation**: <kbd>Alt</kbd>+<kbd>Home</kbd> returns to the URL Nyala was launched with for the lifetime of the process. It is a normal navigation, so <kbd>Alt</kbd>+<kbd>Left</kbd> returns to the page you were on.
- **Terminal capability gates**: The Block mode and colour cycles skip modes the terminal cannot render. See [Terminal Compatibility](Terminal-Compatibility) and [Block and Colour Modes](Block-and-Colour-Modes).
- **Block-only bindings**: The Block and colour cycles and the palette toggle work only while the Block backend is on screen. The palette toggle also requires terminal palette control and `256` or `grey` mode. See [Block and Colour Modes](Block-and-Colour-Modes).
- **Multiplexer Alt chords**: A multiplexer with custom Alt binds can shadow the Alt chords. The zellij defaults leave <kbd>Alt</kbd>+<kbd>R</kbd>, <kbd>Alt</kbd>+<kbd>B</kbd>, <kbd>Alt</kbd>+<kbd>C</kbd>, and <kbd>Alt</kbd>+<kbd>P</kbd> free. Multiplexer sessions do not expose palette control, so <kbd>Alt</kbd>+<kbd>P</kbd> has no effect there.

## Multiplexer tab hand-off

Pass `--mux-tabs` (or set `NYALA_MUX_TABS=1`) on a shared persistent profile to hand off non-popup new tabs and detached tabs to the host terminal multiplexer. Hand-off uses bare multiplexer CLI commands with zero multiplexer plugins and no background daemon or IPC socket.

Supported multiplexers and commands (each bounded by a 5-second timeout):

| Multiplexer | Detection | Bare CLI command |
|---|---|---|
| Herdr | `HERDR_ENV=1` and `HERDR_PANE_ID` | `herdr tab create [--workspace $HERDR_WORKSPACE_ID] --focus`, then `herdr pane run <pane_id> "exec '<nyala>' '--target' '<id>' ..."` (closes the created tab best-effort on step-2 failure) |
| tmux | `TMUX` | `tmux new-window -- <nyala> --target <id> [flags...]` |
| Zellij | `ZELLIJ` | `zellij action new-tab --close-on-exit -- <nyala> --target <id> [flags...]` |

Nyala spawns the child process attached to the existing live Chromium target with `--target <id>`, forwarding any explicit non-default flags: `--profile`, `--browser`, `--backend`, `--blocks`, `--color`, `--kitty-transport`, `--iterm2-format`, and `--mux-tabs`.

When more than one tab is open in Nyala, press <kbd>Alt</kbd>+<kbd>D</kbd> or choose `Detach Tab` in the `☰` menu to move the active tab into a new multiplexer tab or window without closing its Chromium page. The original Nyala instance switches to a surviving tab.

Hand-off falls back to in-Nyala tabs without dropping the navigation in every unsupported case:

- Outside a supported multiplexer, or inside GNU Screen (`STY`).
- When the multiplexer CLI binary is missing, times out, exits non-zero, or returns invalid Herdr JSON.
- In non-shared profile modes (`--private`, `--ssh`, or `--remote-debugging-url`).
- For transient `window.open` popups that retain `window.opener` access.
- When detaching fails during <kbd>Alt</kbd>+<kbd>D</kbd> or `Detach Tab` (streaming resumes on the tab in Nyala).

## Using Nyala as the default browser

Set `BROWSER` in your shell profile on terminal-only or SSH hosts:

```bash
export BROWSER=nyala
```

Tools that honour `BROWSER`, including Python's `webbrowser` module and headless `xdg-open`, then launch Nyala for URLs and local files. On Linux, `xdg-open` uses `BROWSER` when `DISPLAY` and `WAYLAND_DISPLAY` are unset.

When a caller redirects `stdin` or `stdin` is not a read-write terminal, Nyala falls back to `/dev/tty` on Unix (for example, `echo | nyala https://example.com`). Nyala probes capabilities, reads input, and renders frames through the resolved terminal file (`stdin` or `/dev/tty`) rather than `stdout`, so captured `stdout` stays empty. Nyala blocks in the foreground until you quit with <kbd>Ctrl</kbd>+<kbd>Q</kbd> or <kbd>Ctrl</kbd>+<kbd>C</kbd>. On normal quit or launch failure, Nyala restores the terminal and flushes deferred stream warnings to `stderr` before returning control to the caller. On normal quit, Nyala also writes any quit summary (such as `NYALA_FPS_TIMING=1` output) to the controlling TTY after restoration, never to captured `stdout`. Once the viewer's signal handler is active (after startup setup), Nyala restores the terminal and flushes deferred stream warnings to `stderr` before exiting on a terminating signal (`SIGHUP`, `SIGINT`, `SIGQUIT`, or `SIGTERM`).

### Debian and Ubuntu `www-browser`

Nyala packages do not register the `www-browser` alternative automatically. To point `www-browser` at Nyala on Debian or Ubuntu, register it manually:

```bash
sudo update-alternatives --install /usr/bin/www-browser www-browser "$(command -v nyala)" 50
sudo update-alternatives --config www-browser
```

### Known limitations

- **Single URL only**: Nyala accepts one URL or local path argument per invocation (or `--target <id>` with no URL) and exits with an error when given more than one.
- **Accepted schemes**: Nyala accepts only `http`, `https`, `file`, existing local paths, and bare hosts (which gain `https://`). Nyala rejects other explicit and opaque schemes such as `mailto:`, `javascript:`, `data:`, and `about:`.
- **Controlling terminal required**: Opening a page with no controlling terminal fails promptly with a non-zero exit status before launching Chromium. On Windows, `stdin` must be attached to a console because `/dev/tty` fallback applies to Unix only. `nyala targets` requires no controlling terminal.
- **Remote Chromium OAuth callbacks**: Loopback callbacks (`127.0.0.1:<port>`) do not cross hosts when Nyala uses `--remote-debugging-url`. See [Remote Chromium and Proxies](Remote-Chromium-and-Proxies#oauth-loopback-callbacks).
- **Not built into Nyala**: Nyala does not render Markdown files to HTML, split terminal multiplexer panes, install multiplexer plugins, or provide a background control socket or daemon. Optional `--mux-tabs` hand-off opens new tabs or windows through bare multiplexer CLI commands only.
