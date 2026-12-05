// Package app holds the Nyala command-line surface and its dispatch. It owns one
// CLI struct, parsed by kong in cmd/nyala, and routes a parsed run to the
// engine and viewer. The dispatch is thin: it validates the URL, checks that
// the launch flags agree with the launch mode, and drives the live screencast
// loop. Nyala launches Chromium with a persistent or private profile by
// default, or attaches to a running Chromium through --remote-debugging-url
// and then sets no profile or executable at all. It holds no rendering logic
// of its own.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/alecthomas/kong"
	"github.com/charmbracelet/x/ansi"

	"github.com/wimpysworld/nyala/internal/engine"
	"github.com/wimpysworld/nyala/internal/sshtunnel"
	"github.com/wimpysworld/nyala/internal/viewer"
)

// CLI is the parsed Nyala command line. cmd/nyala binds it to kong; the fields
// carry the colour mode, the target URL, optional browser and profile paths,
// the private-profile policy, and the remote debugging URL that attaches to a
// running Chromium instead of launching one.
type CLI struct {
	Version kong.VersionFlag `help:"Show version."`

	// Color is the viewer colour mode.
	Color ColorFlag `help:"Viewer colour mode: auto, truecolor, 256, or grey." default:"auto" enum:"auto,truecolor,256,grey"`

	// Backend selects the starting renderer: auto, block, kitty, iterm2, or
	// sixel. auto detects the terminal's best supported backend; a named backend
	// fails fast when the terminal cannot run it. Alt+R cycles all supported
	// backends.
	Backend string `help:"Renderer backend: auto, block, kitty, iterm2, or sixel." default:"auto" enum:"auto,block,kitty,iterm2,sixel"`

	// Blocks selects the block glyph mode: auto, sextant, or quadrant. On the
	// interactive path auto and sextant render sextant when the terminal
	// supports it and degrade to quadrant otherwise; quadrant forces quadrant.
	Blocks string `help:"Block glyph mode: auto, sextant, or quadrant." name:"blocks" default:"auto" enum:"auto,sextant,quadrant"`

	// Browser is the browser launcher to drive. Empty uses environment overrides,
	// then Chrome/Chromium discovery, then Brave and Edge.
	Browser string `help:"Browser executable. Defaults to $NYALA_BROWSER, $CHROME_PATH, then Chrome/Chromium, Brave and Edge discovery." name:"browser"`

	// Profile is the directory used for persistent browser profile data. Empty
	// resolves from the environment and the user's data directory.
	Profile string `help:"Browser profile directory. Defaults to $NYALA_PROFILE, $XDG_DATA_HOME/nyala/profile, or ~/.local/share/nyala/profile. Brave and Edge defaults add -brave or -edge."`

	// Private uses a disposable browser profile and ignores persistent profile settings.
	Private bool `help:"Use a disposable browser profile and ignore --profile." name:"private"`

	// SSH tunnels managed local Chromium traffic through a dynamic OpenSSH
	// SOCKS5 proxy so remote localhost services load locally. It excludes
	// --remote-debugging-url and defaults to a host-scoped persistent profile.
	SSH string `help:"Tunnel traffic through a dynamic SSH SOCKS5 proxy (host, user@host, or SSH config alias). Excludes --remote-debugging-url." name:"ssh"`

	// RemoteDebuggingURL attaches to a running Chromium at its debugging
	// endpoint instead of launching one. It excludes --browser, --profile,
	// --private, and --ssh. Kong reads NYALA_REMOTE_DEBUGGING_URL for it at
	// parse time, unlike the engine-side environment lookups for --browser and
	// --profile, because validateLaunchMode checks the flag here in app.
	RemoteDebuggingURL string `help:"Attach to a running Chromium at http://host:port or ws://host:port/devtools/browser/<id> instead of launching one. Excludes --browser, --profile, --private, and --ssh." name:"remote-debugging-url" env:"NYALA_REMOTE_DEBUGGING_URL"`

	// Target attaches to an existing page target ID in the shared persistent
	// profile instead of opening a URL. It excludes <url>, --private, --ssh,
	// --remote-debugging-url, and targets.
	Target string `help:"Attach to an existing page target ID in the shared persistent profile instead of opening a URL. Excludes <url>, --private, --ssh, --remote-debugging-url, and targets." name:"target"`

	// MuxTabs enables bare-CLI multiplexer hand-off for non-popup new tabs and
	// user-triggered detach (Alt+D) on a shared persistent profile, falling back
	// to Layer 1 in-Nyala tabs when unavailable.
	MuxTabs bool `help:"Hand off new tabs to the host terminal multiplexer (Herdr, tmux, or Zellij) on a shared persistent profile, falling back to in-Nyala tabs." name:"mux-tabs" env:"NYALA_MUX_TABS"`

	// DisableFrameRateLimit removes Chromium's browser frame-rate limit. It does
	// not control terminal or display synchronisation.
	DisableFrameRateLimit bool `help:"Disable Chromium's browser frame-rate limit." name:"disable-frame-rate-limit"`

	// KittyTransport selects the Kitty graphics transmission medium: auto
	// resolves it from the startup probe and the allow and deny lists, direct
	// forces the in-band PNG path, and shm forces the shared-memory fast path.
	KittyTransport string `help:"Kitty graphics transport: auto, direct, or shm." name:"kitty-transport" default:"auto" enum:"auto,direct,shm"`

	// ITerm2Format selects the browser screencast format for the iTerm2
	// backend: jpeg streams JPEG q90 passthrough, and png streams lossless PNG
	// passthrough.
	ITerm2Format string `help:"iTerm2 image format: jpeg or png." name:"iterm2-format" default:"jpeg" enum:"jpeg,png"`

	// Targets lists live CDP endpoints for the resolved persistent profile.
	Targets TargetsCmd `cmd:"" help:"List live CDP targets for the resolved profile."`

	// Open opens a URL or local file in the terminal browser.
	Open OpenCmd `arg:"" name:"url" help:"URL to open."`
}

// HelpPrinter prints kong help while omitting hidden positional arguments.
// Kong's default Node.Summary and positional-argument table ignore hidden:""
// on positional fields, so filtering them before delegating keeps --help
// showing only <url> while ExtraURLs still catches multiple URL arguments.
func HelpPrinter(options kong.HelpOptions, ctx *kong.Context) error {
	type savedPositionals struct {
		node *kong.Node
		pos  []*kong.Positional
	}
	var restore []savedPositionals
	_ = kong.Visit(ctx.Model.Node, func(n kong.Visitable, next kong.Next) error {
		if node, ok := n.(*kong.Node); ok && len(node.Positional) > 0 {
			visible := make([]*kong.Positional, 0, len(node.Positional))
			for _, arg := range node.Positional {
				if !arg.Tag.Hidden {
					visible = append(visible, arg)
				}
			}
			if len(visible) != len(node.Positional) {
				restore = append(restore, savedPositionals{node: node, pos: node.Positional})
				node.Positional = visible
			}
		}
		return next(nil)
	})
	defer func() {
		for _, s := range restore {
			s.node.Positional = s.pos
		}
	}()
	return kong.DefaultHelpPrinter(options, ctx)
}

// Run dispatches the parsed CLI on the given tty. Defining Run on *CLI also
// tells kong that root invocations without a subcommand or positional <url>
// (such as --target <id>) may run directly and proceed to AfterApply.
func (c *CLI) Run(version string, tty *os.File) error {
	return Run(*c, version, tty)
}

// TargetsCmd holds the flags for the read-only targets subcommand.
type TargetsCmd struct {
	// JSON outputs live target metadata as machine-readable JSON.
	JSON bool `help:"Output live targets as JSON." name:"json"`
}

// OpenCmd holds the positional URL argument for opening a page in the terminal.
type OpenCmd struct {
	// URL is the page or local file to open. An existing local path resolves to
	// an absolute file:// URL, a bare host gains an https:// scheme, http,
	// https, and file schemes are accepted, and others are rejected. It is
	// optional in Kong so --target <id> can attach without a URL; AfterApply and
	// Run require exactly one of <url> or --target <id>.
	URL string `arg:"" optional:"" help:"URL to open."`

	// ExtraURLs captures any trailing positional arguments so AfterApply and Run
	// can reject multiple URL arguments with a clear single-URL error while
	// keeping --help showing only <url>.
	ExtraURLs []string `arg:"" optional:"" hidden:""`
}

// ColorFlag is the --color value. Kong decodes it through UnmarshalText
// before the enum check, so the unadvertised "gray" spelling parses to the
// same mode while help output and enum errors advertise "grey" only.
type ColorFlag string

// UnmarshalText normalises the flag value: "gray" becomes "grey", and every
// other value passes through unchanged for the enum check.
func (c *ColorFlag) UnmarshalText(text []byte) error {
	v := string(text)
	if v == "gray" {
		v = "grey"
	}
	*c = ColorFlag(v)
	return nil
}

// Run dispatches a parsed CLI on the given tty. It rejects multiple URL
// arguments, resolves existing local paths to file:// URLs, prepends https://
// when the URL has no scheme, accepts http, https, and file, and rejects any
// other scheme with a clear error. It configures the Chromium engine from the
// --browser and --profile flags, unless --private bypasses persistent profile
// setup, then runs the interactive viewer. With --remote-debugging-url it
// rejects those three flags, hands the endpoint to the engine, and resolves no
// executable or profile. version is the build version main plumbs through for
// the viewer's About line.
func Run(cli CLI, version string, tty *os.File) error {
	if err := validateOpen(cli); err != nil {
		return err
	}
	var targetURL string
	if cli.Target == "" {
		var err error
		targetURL, err = normaliseURL(cli.Open.URL)
		if err != nil {
			return err
		}
	}
	chromium := engine.New(cli.Browser)
	sharedProfile := false
	switch {
	case cli.RemoteDebuggingURL != "":
		chromium.SetRemoteDebuggingURL(cli.RemoteDebuggingURL)
	case cli.SSH != "":
		if !cli.Private {
			if err := chromium.SetSSHProfileDir(cli.Profile, cli.SSH); err != nil {
				return err
			}
		}
	case !cli.Private:
		if err := chromium.SetProfileDir(cli.Profile); err != nil {
			return err
		}
		sharedProfile = true
	}
	if cli.Target != "" {
		chromium.SetAttachTargetID(cli.Target)
	}
	var muxHandoff *viewer.MuxHandoff
	if cli.MuxTabs && sharedProfile {
		h := viewer.NewMuxHandoff(viewer.MuxHandoffConfig{
			PropagatedFlags: propagatedMuxFlags(cli),
		})
		if h.Available() {
			muxHandoff = h
			chromium.SetNewTargetHandler(func(targetID string, canAccessOpener bool) bool {
				if canAccessOpener {
					return false
				}
				return h.OpenTarget(targetID) == nil
			})
		}
	}
	var (
		onClose func() error
		fatal   chan os.Signal
	)
	if cli.SSH != "" {
		fatal = viewer.NotifyFatalSignals()
		defer signal.Stop(fatal)

		startCtx, finishStartup := watchStartupSignal(fatal)
		tunnel, err := sshtunnel.Start(startCtx, cli.SSH, tty)
		sig, signalled := finishStartup()
		if err != nil {
			return err
		}
		defer func() { _ = tunnel.Close() }()
		if signalled {
			return fmt.Errorf("start ssh tunnel to %s: interrupted by %s", cli.SSH, sig)
		}
		chromium.SetSSHProxy(tunnel.SOCKSAddr())
		onClose = tunnel.Close
	}
	chromium.SetDisableFrameRateLimit(cli.DisableFrameRateLimit)
	eng := engineAdapter{ChromiumEngine: chromium, onClose: onClose, muxHandoff: muxHandoff}
	return viewer.StreamWithFatalSignals(eng, targetURL, tty, string(cli.Color), cli.Backend, cli.Blocks, cli.KittyTransport, cli.ITerm2Format, version, fatal)
}

// propagatedMuxFlags builds the explicit, non-default CLI flags forwarded to
// child Nyala processes spawned via multiplexer tab hand-off.
func propagatedMuxFlags(cli CLI) []string {
	var flags []string
	if cli.Profile != "" {
		flags = append(flags, "--profile", cli.Profile)
	}
	if cli.Browser != "" {
		flags = append(flags, "--browser", cli.Browser)
	}
	if cli.Backend != "" && cli.Backend != "auto" {
		flags = append(flags, "--backend", cli.Backend)
	}
	if cli.Blocks != "" && cli.Blocks != "auto" {
		flags = append(flags, "--blocks", cli.Blocks)
	}
	if cli.Color != "" && cli.Color != "auto" {
		flags = append(flags, "--color", string(cli.Color))
	}
	if cli.KittyTransport != "" && cli.KittyTransport != "auto" {
		flags = append(flags, "--kitty-transport", cli.KittyTransport)
	}
	if cli.ITerm2Format != "" && cli.ITerm2Format != "jpeg" {
		flags = append(flags, "--iterm2-format", cli.ITerm2Format)
	}
	if cli.MuxTabs {
		flags = append(flags, "--mux-tabs")
	}
	return flags
}

// watchStartupSignal bridges fatal signals into a context for pre-viewer
// startup without unregistering fatal. A received signal is re-queued so a
// caller whose startup raced signal delivery still observes it on finish,
// while a clean startup leaves fatal armed for viewer.StreamWithFatalSignals.
func watchStartupSignal(fatal chan os.Signal) (context.Context, func() (os.Signal, bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	stopWatch := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case sig := <-fatal:
			select {
			case fatal <- sig:
			default:
			}
			cancel()
		case <-stopWatch:
		}
	}()
	return ctx, func() (os.Signal, bool) {
		close(stopWatch)
		<-watchDone
		cancel()
		select {
		case sig, ok := <-fatal:
			return sig, ok
		default:
			return nil, false
		}
	}
}

// RunTargets inspects the managed Chromium profile resolved from cli and writes
// live browser and page target endpoints to out as indented JSON or readable
// plain text. It rejects --private, does not require a controlling terminal,
// and never launches a browser or creates profile files.
func RunTargets(ctx context.Context, cli CLI, out io.Writer) error {
	if err := validateTargetsMode(cli); err != nil {
		return err
	}
	result, err := engine.ListTargets(ctx, cli.Profile, cli.Browser)
	if err != nil {
		return err
	}
	return writeTargets(out, result, cli.Targets.JSON)
}

func writeTargets(out io.Writer, result engine.LiveTargets, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(result)
	}
	if result.BrowserWebSocketURL == "" {
		_, err := fmt.Fprintf(out, "No live browser for profile %s\n", sanitiseTerminalText(result.Profile))
		return err
	}
	if _, err := fmt.Fprintf(out, "Profile: %s\nBrowser: %s\n",
		sanitiseTerminalText(result.Profile),
		sanitiseTerminalText(result.BrowserWebSocketURL),
	); err != nil {
		return err
	}
	if len(result.Targets) == 0 {
		_, err := fmt.Fprintln(out, "No open page targets.")
		return err
	}
	for _, target := range result.Targets {
		if _, err := fmt.Fprintf(out, "Target: %s\n  Title: %s\n  URL:   %s\n  WS:    %s\n",
			sanitiseTerminalText(target.ID),
			sanitiseTerminalText(target.Title),
			sanitiseTerminalText(target.URL),
			sanitiseTerminalText(target.WebSocketDebuggerURL),
		); err != nil {
			return err
		}
	}
	return nil
}

// sanitiseTerminalText strips ANSI escape sequences, C0/DEL/C1 control runes,
// Unicode bidirectional control runes, and invalid UTF-8 bytes so
// page-controlled metadata cannot manipulate the terminal or forge extra lines
// in plain-text output.
func sanitiseTerminalText(s string) string {
	stripped := ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(stripped))
	for i := 0; i < len(stripped); {
		r, size := utf8.DecodeRuneInString(stripped[i:])
		i += size
		if (r == utf8.RuneError && size == 1) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// engineAdapter wraps a ChromiumEngine to satisfy viewer.Engine. The viewer
// declares the methods it needs with terminal-neutral parameters, so it never
// imports the engine package; the adapter maps the viewer's string key code to
// the engine's Key and runs any post-close teardown callback (such as stopping an
// SSH tunnel) after ChromiumEngine.Close. The other methods pass straight
// through.
type engineAdapter struct {
	*engine.ChromiumEngine
	onClose    func() error
	muxHandoff *viewer.MuxHandoff
}

// CanDetachTab reports whether multiplexer tab hand-off is configured and
// available for this session.
func (a engineAdapter) CanDetachTab() bool {
	return a.muxHandoff != nil && a.muxHandoff.Available()
}

// DetachTab hands the active owned tab off to the configured host terminal
// multiplexer without closing its Chromium target.
func (a engineAdapter) DetachTab() bool {
	if a.ChromiumEngine == nil || a.muxHandoff == nil || !a.muxHandoff.Available() {
		return false
	}
	return a.ChromiumEngine.DetachTab(func(targetID string) bool {
		return a.muxHandoff.OpenTarget(targetID) == nil
	})
}

// Close tears down the Chromium engine and then runs any post-close teardown
// callback such as closing an SSH tunnel.
func (a engineAdapter) Close() error {
	var err error
	if a.ChromiumEngine != nil {
		err = a.ChromiumEngine.Close()
	}
	if a.onClose != nil {
		err = errors.Join(err, a.onClose())
	}
	return err
}

// SendKey maps a viewer key code to an engine Key. The engine dispatches every
// stroke code (Tab, Enter, and the caret keys such as ArrowUp and PageDown) as
// a full key stroke, so Chromium runs the key's own default action. The viewer's
// two pseudo-codes map to a modified stroke here, because the viewer seam
// carries only a code string: ShiftTab (the CSI Z backtab) is a Tab stroke
// carrying the CDP Shift bit, and SelectAll (Ctrl+A) is an A stroke carrying the
// Ctrl bit, which Chromium reads as its own select-all.
func (a engineAdapter) SendKey(code string) {
	a.ChromiumEngine.SendKey(engineKey(code))
}

// engineKey maps one viewer key code to the engine Key it dispatches. Every
// code but the two pseudo-codes passes through unmodified.
func engineKey(code string) engine.Key {
	// CDP modifier bits: Ctrl=2, Shift=8.
	switch code {
	case "ShiftTab":
		return engine.Key{Code: "Tab", Mod: 8}
	case "SelectAll":
		return engine.Key{Code: "KeyA", Mod: 2}
	default:
		return engine.Key{Code: code}
	}
}

// FindState maps the engine's page-search snapshot to the viewer's. The counts
// come from the engine's own state, so the read never waits on Chromium.
func (a engineAdapter) FindState() viewer.FindState {
	s := a.ChromiumEngine.FindState()
	return viewer.FindState{
		Query:   s.Query,
		Total:   s.Total,
		Current: s.Current,
		Pending: s.Pending,
		Failed:  s.Failed,
	}
}

// Selection maps the engine's copy outcome to the viewer's SelectionResult.
func (a engineAdapter) Selection() viewer.SelectionResult {
	res := a.ChromiumEngine.Selection()
	return viewer.SelectionResult{
		Text:    res.Text,
		Over:    res.Over,
		Refused: res.Refused,
	}
}

// SendNav maps a viewer navigation request to the engine's NavAction. The
// engine owns the launch URL and the navigation path.
func (a engineAdapter) SendNav(action viewer.NavAction) {
	a.ChromiumEngine.SendNav(navAction(action))
}

// navAction maps the viewer navigation enum to the engine's.
func navAction(a viewer.NavAction) engine.NavAction {
	switch a {
	case viewer.NavBack:
		return engine.NavBack
	case viewer.NavForward:
		return engine.NavForward
	case viewer.NavHome:
		return engine.NavHome
	default:
		return engine.NavReload
	}
}

// SendMouse maps a viewer mouse event to the engine's terminal-neutral
// MouseEvent. The fields mirror each other; the engine converts the cell to
// CSS pixels and dispatches over CDP.
func (a engineAdapter) SendMouse(ev viewer.MouseEvent) {
	a.ChromiumEngine.SendMouse(engine.MouseEvent{
		Action:  mouseAction(ev.Action),
		Button:  mouseButton(ev.Button),
		Mod:     ev.Mod,
		Col:     ev.Col,
		Row:     ev.Row,
		WheelDX: ev.WheelDX,
		WheelDY: ev.WheelDY,
	})
}

// mouseAction maps the viewer mouse action enum to the engine's.
func mouseAction(a viewer.MouseAction) engine.MouseAction {
	switch a {
	case viewer.MouseActionRelease:
		return engine.MouseActionRelease
	case viewer.MouseActionWheel:
		return engine.MouseActionWheel
	case viewer.MouseActionMove:
		return engine.MouseActionMove
	default:
		return engine.MouseActionPress
	}
}

// mouseButton maps the viewer mouse button enum to the engine's. The no-button
// value needs its own arm rather than the default one: the default answers Left,
// so every hover would forge a held left button and Chromium would read the
// motion as a drag. The default stays for the viewer's Back and Forward buttons,
// which the viewer takes as history navigation and never forwards here, so it is
// only ever a safety net.
func mouseButton(b viewer.MouseButton) engine.MouseButton {
	switch b {
	case viewer.MouseButtonMiddle:
		return engine.MouseButtonMiddle
	case viewer.MouseButtonRight:
		return engine.MouseButtonRight
	case viewer.MouseButtonNone:
		return engine.MouseButtonNone
	default:
		return engine.MouseButtonLeft
	}
}

// AfterApply is kong's post-apply hook, so conflicting launch flags, invalid
// URLs, and invalid --target combinations fail at parse time when opening or
// attaching while allowing the targets subcommand to run even when
// NYALA_REMOTE_DEBUGGING_URL or NYALA_MUX_TABS is set in the environment and
// rejecting incompatible flags on targets.
func (c *CLI) AfterApply(ctx *kong.Context) error {
	if ctx.Command() == "targets" {
		return validateTargetsMode(*c)
	}
	return validateOpen(*c)
}

func validateExtraURLs(open OpenCmd) error {
	if len(open.ExtraURLs) > 0 {
		return fmt.Errorf("expected a single URL, got %d", 1+len(open.ExtraURLs))
	}
	return nil
}

// maxTargetIDLen caps --target values to a safe CDP target identifier bound.
const maxTargetIDLen = 128

// validateTargetID checks that id contains only safe ASCII CDP target ID
// characters (letters, digits, hyphens, and underscores) within maxTargetIDLen.
func validateTargetID(id string) error {
	if len(id) == 0 || len(id) > maxTargetIDLen {
		return fmt.Errorf("invalid --target %q: target ID must be 1 to %d ASCII letters, digits, hyphens, or underscores", id, maxTargetIDLen)
	}
	for i := range len(id) {
		c := id[i]
		ok := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-'
		if !ok {
			return fmt.Errorf("invalid --target %q: target ID must be 1 to %d ASCII letters, digits, hyphens, or underscores", id, maxTargetIDLen)
		}
	}
	return nil
}

// validateOpen requires exactly one of positional <url> or --target <id>,
// validates target-attach exclusions and characters, and checks URL syntax and
// launch-mode flags.
func validateOpen(cli CLI) error {
	if cli.Target != "" {
		if cli.Open.URL != "" || len(cli.Open.ExtraURLs) > 0 {
			return errors.New("--target cannot be combined with a positional <url>")
		}
		if cli.Private {
			return errors.New("--target cannot be combined with --private: --target attaches to a shared persistent profile")
		}
		if cli.SSH != "" {
			return errors.New("--target cannot be combined with --ssh: --ssh uses an exclusive browser profile")
		}
		if cli.RemoteDebuggingURL != "" {
			return errors.New("--target cannot be combined with --remote-debugging-url: --target attaches to the shared managed profile")
		}
		return validateTargetID(cli.Target)
	}
	if cli.Open.URL == "" {
		return errors.New("expected a <url> argument or --target <id>")
	}
	if err := validateExtraURLs(cli.Open); err != nil {
		return err
	}
	if err := validateLaunchMode(cli); err != nil {
		return err
	}
	_, err := normaliseURL(cli.Open.URL)
	return err
}

// validateTargetsMode rejects --private, --ssh, and --target on the targets
// subcommand. It ignores --mux-tabs and NYALA_MUX_TABS so ambient viewer
// environment variables do not break target discovery.
func validateTargetsMode(cli CLI) error {
	if cli.Private {
		return errors.New("targets cannot be combined with --private: disposable profiles are excluded")
	}
	if cli.SSH != "" {
		return errors.New("targets cannot be combined with --ssh: pass --profile to inspect a host-scoped SSH profile")
	}
	if cli.Target != "" {
		return errors.New("targets cannot be combined with --target: targets lists live page targets without attaching")
	}
	return nil
}

// validateLaunchMode checks that the launch flags agree with the launch mode.
// With --remote-debugging-url, Nyala does not launch Chromium, so --browser,
// --profile, --private, and --ssh are rejected, and the endpoint must carry an
// http, https, ws, or wss scheme. With --ssh alone, the SSH target is
// validated against option injection and unsafe path characters.
func validateLaunchMode(cli CLI) error {
	if cli.RemoteDebuggingURL != "" {
		var flag string
		switch {
		case cli.Browser != "":
			flag = "--browser"
		case cli.Profile != "":
			flag = "--profile"
		case cli.Private:
			flag = "--private"
		case cli.SSH != "":
			flag = "--ssh"
		}
		if flag != "" {
			return fmt.Errorf("--remote-debugging-url cannot be combined with %s: Nyala does not launch Chromium when it attaches to %s", flag, cli.RemoteDebuggingURL)
		}
		parsed, err := url.Parse(cli.RemoteDebuggingURL)
		if err != nil {
			return fmt.Errorf("invalid --remote-debugging-url %q: %w", cli.RemoteDebuggingURL, err)
		}
		switch parsed.Scheme {
		case "http", "https", "ws", "wss":
			return nil
		default:
			return fmt.Errorf("unsupported --remote-debugging-url scheme %q in %s (want http, https, ws, or wss)", parsed.Scheme, cli.RemoteDebuggingURL)
		}
	}
	if cli.SSH != "" {
		if err := sshtunnel.ValidateTarget(cli.SSH); err != nil {
			return fmt.Errorf("invalid --ssh target %q: %w", cli.SSH, err)
		}
	}
	return nil
}

// normaliseURL resolves an explicit URL, an existing local file path, or a
// bare host into a validated URL. Explicit :// schemes accept only http,
// https, and file; existing local paths resolve to percent-escaped absolute
// file:// URLs; opaque unsupported schemes are rejected without mistaking
// host:port for a scheme; remaining inputs gain https://.
func normaliseURL(raw string) (string, error) {
	if idx := strings.Index(raw, "://"); idx == 0 || (idx > 0 && isURLScheme(raw[:idx])) {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("invalid URL %q: %w", raw, err)
		}
		switch parsed.Scheme {
		case "http", "https", "file":
			return raw, nil
		default:
			return "", fmt.Errorf("unsupported URL scheme %q (want http, https, or file)", parsed.Scheme)
		}
	}

	fileURL, ok, err := localFileURL(raw)
	if err != nil {
		return "", err
	}
	if ok {
		return fileURL, nil
	}

	if scheme, ok := opaqueScheme(raw); ok {
		switch scheme {
		case "http", "https", "file":
			return "", fmt.Errorf("invalid URL %q: missing // after %s scheme", raw, scheme)
		default:
			return "", fmt.Errorf("unsupported URL scheme %q (want http, https, or file)", scheme)
		}
	}

	candidate := "https://" + raw
	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", fmt.Errorf("invalid URL %q: %w", candidate, err)
	}
	switch parsed.Scheme {
	case "http", "https", "file":
		return candidate, nil
	default:
		return "", fmt.Errorf("unsupported URL scheme %q (want http, https, or file)", parsed.Scheme)
	}
}

func expandHome(raw string) string {
	if raw == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
		return raw
	}
	if strings.HasPrefix(raw, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(raw, `~\`)) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, raw[2:])
		}
	}
	return raw
}

func localFileURL(raw string) (string, bool, error) {
	candidate := expandHome(raw)
	if _, err := os.Stat(candidate); err != nil { //nolint:gosec // User-supplied CLI path checked intentionally for local file browsing.
		return "", false, nil
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", false, fmt.Errorf("resolve local path %q: %w", raw, err)
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String(), true, nil
}

func opaqueScheme(raw string) (string, bool) {
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return "", false
	}
	scheme := raw[:colon]
	if !isURLScheme(scheme) || isHostPort(scheme, raw[colon+1:]) {
		return "", false
	}
	return strings.ToLower(scheme), true
}

func isURLScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isAlpha {
				return false
			}
			continue
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func isHostPort(host, rest string) bool {
	if strings.ContainsRune(host, '+') {
		return false
	}
	if idx := strings.IndexAny(rest, "/?#"); idx >= 0 {
		rest = rest[:idx]
	}
	if rest == "" {
		return false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
}
