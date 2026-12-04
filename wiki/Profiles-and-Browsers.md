# Profiles and Browsers

Nyala requires a Chromium-based browser at runtime and stores browser state in persistent profiles by default. To attach to an already-running Chrome or Chromium instead of launching a managed browser, see [Remote Chromium and Proxies](Remote-Chromium-and-Proxies).

## Browser discovery

Nyala resolves the browser executable in this precedence order:

1. Explicit `--browser` flag
2. `NYALA_BROWSER` environment variable
3. `CHROME_PATH` environment variable
4. Automatic discovery

Without an override, Nyala searches for Chrome/Chromium before Brave, then Microsoft Edge. Within each browser family, Nyala checks `PATH`, known installation paths, active Nix profiles on Linux and macOS, and then known packaged launchers.

Automatic discovery checks ordinary installation names and stable-channel paths. Pass an explicit executable path for preview channels, portable builds, or custom installation directories.

Nyala keeps the selected browser during crash recovery. When a launch or protocol failure happens, Nyala reports that browser instead of trying another family.

Nyala detects Snap and Flatpak launchers, but their confinement can block profile access or browser startup. Nyala does not change their permissions or sandbox settings. Use a native package when a confined browser cannot start.

## Persistent profiles

Nyala keeps cookies, logins, site data, and browser settings between runs. Profile resolution follows this order:

1. Explicit `--profile` flag
2. `NYALA_PROFILE` environment variable
3. Default directory under `$XDG_DATA_HOME/nyala` (or `~/.local/share/nyala`), split by browser family:

| Browser family | Profile directory |
|---|---|
| Chrome/Chromium | `profile` |
| Brave | `profile-brave` |
| Microsoft Edge | `profile-edge` |

Explicit profile paths stay unchanged. Nyala does not migrate cookies or logins between browser families. A persistent profile records its browser family and rejects a different family. Choose a separate Nyala profile when switching families rather than your personal browser profile.

Choose another persistent profile or start with a disposable one:

```bash
nyala --profile /path/to/nyala-profile example.com
nyala --private example.com
```

Several `nyala` instances share one profile and one Chromium process, so a login in one instance is visible in the others after reload.

`--private` uses a disposable profile and ignores `--profile`, `NYALA_PROFILE`, and the default persistent profile.

To clear saved browser state, quit every `nyala` instance that uses the profile (Chromium exits only when the last instance closes), then delete the resolved profile directory.

To inspect the live shared Chromium process and open page targets for a persistent profile without launching a browser, run:

```bash
nyala targets
nyala targets --json
```

`nyala targets` follows the same persistent profile and browser-family resolution (`--profile`, `NYALA_PROFILE`, `--browser`, `NYALA_BROWSER`, `CHROME_PATH`, and the `-brave` or `-edge` default suffixes). Disposable `--private` profiles are excluded. See [CLI and Keys](CLI-and-Keys#live-cdp-targets) for JSON fields and empty-state behaviour.

> [!WARNING]
> `chromedp` launches Chromium with `--password-store=basic` and `--use-mock-keychain`. Saved passwords are stored in the plain `Login Data` file inside the profile, not in the desktop keychain. Protect the profile directory as sensitive data.
>
> A live managed Chromium also exposes Chrome DevTools Protocol (CDP) on loopback `127.0.0.1`. Any local user or process that can reach `127.0.0.1` gains full control of that profile's browser session, including every open tab, cookie, and saved login. Never forward or expose the debugging port beyond `127.0.0.1`.
