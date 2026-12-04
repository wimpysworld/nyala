# Remote Chromium and Proxies

Nyala can attach to an already-running Chrome or Chromium over the Chrome DevTools Protocol (CDP) and can route managed browser launches through standard proxy environment variables.

## Attach to a remote Chromium

Nyala can drive a Chrome or Chromium instance that is already running instead of launching one. The common case is Nyala on a remote development machine, reached over SSH, driving Chrome on your laptop. The browser and the logins you make in it live on the laptop, while Nyala renders the pages in your terminal.

### Setup recipe

1. On the laptop, start Chrome with a dedicated profile directory and the debugging port. Chrome 136 and later refuse `--remote-debugging-port` on the default profile, so `--user-data-dir` is required. That profile persists between runs, so you log in to your sites once.

   On Linux:

   ```bash
   google-chrome --user-data-dir="$HOME/.local/share/nyala-remote" --remote-debugging-port=9222
   ```

   Use `chromium` in place of `google-chrome` when that is the installed binary.

   On macOS:

   ```bash
   /Applications/Google\ Chrome.app/Contents/MacOS/Google\ Chrome --user-data-dir="$HOME/Library/Application Support/nyala-remote" --remote-debugging-port=9222
   ```

2. Open a reverse tunnel from the laptop to the development machine so port 9222 on the development machine reaches Chrome on the laptop:

   ```bash
   ssh -R 9222:127.0.0.1:9222 devbox
   ```

3. In that SSH session, point Nyala at the tunnelled port:

   ```bash
   nyala --remote-debugging-url http://127.0.0.1:9222 example.com
   ```

The environment variable `NYALA_REMOTE_DEBUGGING_URL` sets the same value. A shell profile on the development machine can set it to make remote attach the default for that host.

### Accepted URL forms

Nyala accepts two URL forms:

- `http://host:port`: the debugging port itself. Nyala requests `/json/version` at that address for the browser websocket and connects to it.
- `ws://host:port/devtools/browser/<id>`: the websocket address, as reported by `/json/version` or the `DevToolsActivePort` file in the profile. Nyala uses it as given.

Use the `http` form unless you have a reason to pin one browser socket. `https` and `wss` are accepted with the same meaning. Any other scheme is rejected.

### Flag restrictions

`--remote-debugging-url` cannot be combined with `--browser`, `--profile`, or `--private`. Nyala does not launch Chromium in this mode, so each of those flags is rejected with an error that names it. Managed launch stays the default when the flag is absent. See [Profiles and Browsers](Profiles-and-Browsers) for managed browser options.

### What you see and what you lose

A headed Chrome opens one new window on the laptop for each Nyala instance, and Nyala renders that window in your terminal. Because the remote browser fixed its own settings when it started, Nyala cannot change them.

The paint density is the laptop's device scale, not the scale Nyala derives from your terminal. Nyala sets the CSS layout size only and fits the frame to the terminal grid, as it does after a zoom-in, so the picture can be softer than a managed launch.

Remote attach loses these controls:

- executable path (`--browser`, `NYALA_BROWSER`, `CHROME_PATH`)
- profile directory and lock
- window size
- device scale factor
- headless mode
- GPU flags
- audio unmute and the autoplay policy
- `--disable-frame-rate-limit`
- proxy server and bypass list
- smooth-scrolling suppression
- keep-alive

The proxy environment variables have no effect on a remote browser, but proxy authentication over the DevTools Protocol still works.

### Lifecycle and reconnection

On Linux, keep at least one tab of your own open in the remote Chrome. Chrome on Linux exits when its last window closes, and Nyala closes its own window when it quits. Chrome on macOS keeps running with no window. Nyala never closes or kills the remote browser. On quit, Nyala closes only its own window and its own connection.

A dropped SSH tunnel shows as a lost connection. Nyala tears its session down and dials the same URL once a second for up to one minute, so the page returns when the tunnel returns. Restart the `ssh -R` command within that minute and the session heals. After one minute, Nyala exits and you must start it again.

### OAuth loopback callbacks

Many CLI tools log in by starting a temporary HTTP listener on `127.0.0.1:<port>` on the SSH host and opening an OAuth URL through `BROWSER=nyala`. When Nyala attaches to Chrome on your laptop with `--remote-debugging-url`, the identity provider redirects Chrome to `http://127.0.0.1:<port>`. Chrome connects to `127.0.0.1` on the laptop, not the SSH host, so the callback never reaches the CLI listener.

Three workarounds handle this split:

- **Use managed Chromium on the SSH host**: unset `NYALA_REMOTE_DEBUGGING_URL` (or omit `--remote-debugging-url`) for that login command. Chromium then runs on the SSH host and reaches the local `127.0.0.1:<port>` listener directly.
- **Forward a fixed callback port with `ssh -L`**: when the CLI uses a fixed port, forward it from the laptop to the SSH host (for example `ssh -L 8085:127.0.0.1:8085 devbox`). This does not work for random ephemeral ports chosen after the SSH session starts.
- **Use a device-code or copy-paste flow**: when the CLI offers a device-code login or manual redirect-URL paste, use that flow instead of a loopback callback.

> [!CAUTION]
> The debugging port grants full control of that Chrome profile: every open tab, every cookie, every saved login. Bind it to `127.0.0.1` as in the recipe above and reach it over SSH only. Never expose the port on a network interface, and never put it behind a plain port forward on a shared host.

## Proxy configuration

For managed browser launches, Nyala reads the standard proxy environment variables and routes Chromium through them:

- `HTTPS_PROXY`, `HTTP_PROXY`, and `ALL_PROXY` (and their lowercase forms)
- `NO_PROXY` for hosts to skip

A proxy URL with credentials works too. Nyala authenticates over the DevTools Protocol, so the credentials stay out of the process arguments.
