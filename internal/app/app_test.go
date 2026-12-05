package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/alecthomas/kong"
	"github.com/wimpysworld/nyala/internal/engine"
	"github.com/wimpysworld/nyala/internal/viewer"
)

// tryParse runs kong over args against a fresh CLI, the same wiring cmd/nyala
// uses, and returns the parse result without failing the test. Callers that
// expect a clean parse use parse; callers that assert a parse error use this.
func tryParse(args ...string) (CLI, error) {
	var cli CLI
	parser, err := kong.New(
		&cli,
		kong.Name("nyala"),
		kong.Vars{"version": "test"},
		kong.Help(HelpPrinter),
	)
	if err != nil {
		return cli, err
	}
	_, err = parser.Parse(args)
	return cli, err
}

// isolateRemoteEnv clears NYALA_REMOTE_DEBUGGING_URL for the test. Kong reads
// that variable at parse time, so a value left in a developer's shell would
// otherwise reach every parsed CLI and turn a launch-mode test into a remote
// one. t.Setenv restores the shell value when the test ends.
func isolateRemoteEnv(t *testing.T) {
	t.Helper()
	t.Setenv("NYALA_REMOTE_DEBUGGING_URL", "")
	t.Setenv("NYALA_MUX_TABS", "")
	_ = os.Unsetenv("NYALA_MUX_TABS")
}

// parse runs kong over args and fails the test if the parse errors. URL is a
// required positional, so every parse call must supply one. It isolates the
// remote debugging environment first, so every parse test sees a clean CLI.
func parse(t *testing.T, args ...string) CLI {
	t.Helper()
	isolateRemoteEnv(t)
	cli, err := tryParse(args...)
	if err != nil {
		t.Fatalf("parse %v: %v", args, err)
	}
	return cli
}

func TestParseDefaults(t *testing.T) {
	cli := parse(t, "example.com")
	if cli.Color != "auto" {
		t.Errorf("Color = %q, want %q by default", cli.Color, "auto")
	}
	if cli.Browser != "" {
		t.Errorf("Browser = %q, want empty by default", cli.Browser)
	}
	if cli.Profile != "" {
		t.Errorf("Profile = %q, want empty by default", cli.Profile)
	}
	if cli.Private {
		t.Error("Private = true, want false by default")
	}
	if cli.DisableFrameRateLimit {
		t.Errorf("DisableFrameRateLimit = true, want false by default")
	}
	if cli.RemoteDebuggingURL != "" {
		t.Errorf("RemoteDebuggingURL = %q, want empty by default", cli.RemoteDebuggingURL)
	}
}

// TestParseRemoteDebuggingURL pins both routes into the field: the flag, and
// the NYALA_REMOTE_DEBUGGING_URL variable that kong reads when the flag is
// absent. The env route matters because validateLaunchMode reads the field in
// app rather than the engine, so a lost env tag would silently drop the
// variable.
func TestParseRemoteDebuggingURL(t *testing.T) {
	const endpoint = "http://127.0.0.1:9222"
	t.Run("flag", func(t *testing.T) {
		cli := parse(t, "--remote-debugging-url", endpoint, "example.com")
		if cli.RemoteDebuggingURL != endpoint {
			t.Errorf("--remote-debugging-url %q: RemoteDebuggingURL = %q, want %q", endpoint, cli.RemoteDebuggingURL, endpoint)
		}
	})
	t.Run("env", func(t *testing.T) {
		isolateRemoteEnv(t)
		t.Setenv("NYALA_REMOTE_DEBUGGING_URL", endpoint)
		cli, err := tryParse("example.com")
		if err != nil {
			t.Fatalf("parse with NYALA_REMOTE_DEBUGGING_URL: %v", err)
		}
		if cli.RemoteDebuggingURL != endpoint {
			t.Errorf("NYALA_REMOTE_DEBUGGING_URL=%q: RemoteDebuggingURL = %q, want %q", endpoint, cli.RemoteDebuggingURL, endpoint)
		}
	})
}

// TestHelpDescribesRemoteAttach pins the help surface for the attach mode: the
// flag name, its environment variable, and the flags it excludes all appear.
func TestHelpDescribesRemoteAttach(t *testing.T) {
	isolateRemoteEnv(t)
	var cli CLI
	var output bytes.Buffer
	parser, err := kong.New(
		&cli,
		kong.Name("nyala"),
		kong.Vars{"version": "test"},
		kong.Writers(&output, &output),
		kong.Exit(func(int) {}),
	)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	_, _ = parser.Parse([]string{"--help"})
	help := strings.Join(strings.Fields(output.String()), " ")
	for _, want := range []string{
		"--remote-debugging-url=STRING",
		"NYALA_REMOTE_DEBUGGING_URL",
		"Attach to a running Chromium",
		"Excludes --browser, --profile, --private, and --ssh ($NYALA_REMOTE_DEBUGGING_URL)",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help is missing %q:\n%s", want, output.String())
		}
	}
}

// TestRunRemoteRejectsLaunchFlags asserts that each launch flag combined with a
// remote endpoint fails in validateLaunchMode. Run receives a nil tty, so an
// error that reaches the viewer would surface as a nil-file failure rather than
// the launch-mode message: the message check proves the rejection came first.
// TestParseRejectsRemoteWithLaunchFlags asserts kong itself refuses an attach
// endpoint combined with a launch flag, so main never reaches Run with the
// invalid pair.
func TestParseRejectsRemoteWithLaunchFlags(t *testing.T) {
	isolateRemoteEnv(t)
	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"browser", []string{"--browser", "/usr/bin/chromium"}, "--browser"},
		{"profile", []string{"--profile", "/tmp/profile"}, "--profile"},
		{"private", []string{"--private"}, "--private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--remote-debugging-url", "http://127.0.0.1:9222"}, tc.args...)
			_, err := tryParse(append(args, "example.com")...)
			if err == nil {
				t.Fatalf("parse with %s and --remote-debugging-url: want an error, got nil", tc.flag)
			}
			if !strings.Contains(err.Error(), tc.flag) || !strings.Contains(err.Error(), "does not launch Chromium") {
				t.Errorf("parse with %s: error = %q", tc.flag, err)
			}
		})
	}
	if _, err := tryParse("--remote-debugging-url", "ftp://host:9222", "example.com"); err == nil {
		t.Error("parse with an ftp endpoint: want an error, got nil")
	}
}

func TestRunRemoteRejectsLaunchFlags(t *testing.T) {
	const endpoint = "http://127.0.0.1:9222"
	for _, tc := range []struct {
		name string
		cli  CLI
		flag string
	}{
		{"browser", CLI{Browser: "/usr/bin/chromium"}, "--browser"},
		{"profile", CLI{Profile: "/tmp/profile"}, "--profile"},
		{"private", CLI{Private: true}, "--private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := tc.cli
			cli.Open.URL = "example.com"
			cli.RemoteDebuggingURL = endpoint
			err := Run(cli, "dev", nil)
			if err == nil {
				t.Fatalf("Run with %s and --remote-debugging-url: want an error, got nil", tc.flag)
			}
			for _, want := range []string{"--remote-debugging-url", tc.flag, "does not launch Chromium"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run with %s: error = %q, want it to mention %q", tc.flag, err, want)
				}
			}
		})
	}
}

// TestRunRemoteRejectsBadScheme asserts an endpoint with a scheme the engine
// cannot attach through fails before the viewer runs, and that the error lists
// the accepted schemes so the user can correct the value.
func TestRunRemoteRejectsBadScheme(t *testing.T) {
	err := Run(CLI{Open: OpenCmd{URL: "example.com"}, RemoteDebuggingURL: "ftp://host:9222"}, "dev", nil)
	if err == nil {
		t.Fatalf("Run(ftp endpoint): want an error, got nil")
	}
	for _, want := range []string{"unsupported --remote-debugging-url scheme", `"ftp"`, "http, https, ws, or wss"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run(ftp endpoint): error = %q, want it to mention %q", err, want)
		}
	}
}

// TestRunRemotePassesValidation asserts a valid endpoint with no launch flags
// passes validateLaunchMode and reaches the viewer's not-a-terminal guard. A
// NYALA_PROFILE that points at an absent directory stays absent, which proves
// the remote arm resolves no profile on the way.
func TestRunRemotePassesValidation(t *testing.T) {
	profileDir := filepath.Join(t.TempDir(), "watched-profile")
	t.Setenv("NYALA_PROFILE", profileDir)

	for _, endpoint := range []string{
		"http://127.0.0.1:9222",
		"https://host:9222",
		"ws://127.0.0.1:9222/devtools/browser/abc",
		"wss://host:9222/devtools/browser/abc",
	} {
		t.Run(endpoint, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("os.Pipe: %v", err)
			}
			defer r.Close()
			defer w.Close()
			err = Run(CLI{Open: OpenCmd{URL: "example.com"}, RemoteDebuggingURL: endpoint}, "dev", r)
			if err == nil {
				t.Fatalf("Run(%q): want the not-a-terminal error, got nil", endpoint)
			}
			if strings.Contains(err.Error(), "--remote-debugging-url") {
				t.Errorf("Run(%q): err = %v, want it past launch-mode validation", endpoint, err)
			}
			if !strings.Contains(err.Error(), "not a terminal") {
				t.Errorf("Run(%q): err = %v, want the not-a-terminal guard", endpoint, err)
			}
		})
	}
	if _, statErr := os.Stat(profileDir); !os.IsNotExist(statErr) {
		t.Fatalf("remote Run profile Stat error = %v, want path absent", statErr)
	}
}

func TestParseProfile(t *testing.T) {
	profileDir := t.TempDir()
	cli := parse(t, "--profile", profileDir, "example.com")
	if cli.Profile != profileDir {
		t.Errorf("--profile %q: Profile = %q, want %q", profileDir, cli.Profile, profileDir)
	}
}

func TestParsePrivate(t *testing.T) {
	profileDir := filepath.Join(t.TempDir(), "ignored-profile")
	cli := parse(t, "--private", "--profile", profileDir, "example.com")
	if !cli.Private {
		t.Error("--private: Private = false, want true")
	}
	if cli.Profile != profileDir {
		t.Errorf("--profile %q with --private: Profile = %q, want parsed value retained", profileDir, cli.Profile)
	}
}

func TestHelpDescribesProfileModes(t *testing.T) {
	var cli CLI
	var output bytes.Buffer
	parser, err := kong.New(
		&cli,
		kong.Name("nyala"),
		kong.Vars{"version": "test"},
		kong.Writers(&output, &output),
		kong.Exit(func(int) {}),
	)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	_, _ = parser.Parse([]string{"--help"})
	help := strings.Join(strings.Fields(output.String()), " ")
	for _, want := range []string{
		"--profile=STRING",
		"Browser profile directory. Defaults to $NYALA_PROFILE",
		"--private",
		"Use a disposable browser profile and ignore --profile.",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help is missing %q:\n%s", want, output.String())
		}
	}
}

func TestParseDisableFrameRateLimit(t *testing.T) {
	cli := parse(t, "--disable-frame-rate-limit", "example.com")
	if !cli.DisableFrameRateLimit {
		t.Errorf("--disable-frame-rate-limit: DisableFrameRateLimit = false, want true")
	}
}

func TestParseURL(t *testing.T) {
	cli := parse(t, "example.com")
	if cli.Open.URL != "example.com" {
		t.Errorf("URL = %q, want the positional argument", cli.Open.URL)
	}
}

func TestParseURLRequired(t *testing.T) {
	if _, err := tryParse(); err == nil {
		t.Errorf("no URL: want a required-argument error, got nil")
	}
}

func TestParseColorOverrides(t *testing.T) {
	for _, mode := range []string{"truecolor", "256", "grey"} {
		cli := parse(t, "--color", mode, "example.com")
		if string(cli.Color) != mode {
			t.Errorf("--color %s: Color = %q, want %q", mode, cli.Color, mode)
		}
	}
}

// TestParseColorGrayAlias pins the unadvertised spelling: gray parses and maps
// to the same grey mode, so both spellings reach the viewer as one value.
func TestParseColorGrayAlias(t *testing.T) {
	cli := parse(t, "--color", "gray", "example.com")
	if cli.Color != "grey" {
		t.Errorf("--color gray: Color = %q, want %q", cli.Color, "grey")
	}
}

func TestParseColorRemovedModes(t *testing.T) {
	for _, mode := range []string{"none", "ansi-tonal", "ansi-grey", "256-adaptive"} {
		if _, err := tryParse("--color", mode, "example.com"); err == nil {
			t.Errorf("--color %s: want a parse error, got nil", mode)
		}
	}
}

// TestHelpAdvertisesGreyOnly pins the help surface: the colour flag advertises
// 256 and grey, and neither the gray alias nor the removed ansi-grey name
// appears.
func TestHelpAdvertisesGreyOnly(t *testing.T) {
	var cli CLI
	var output bytes.Buffer
	parser, err := kong.New(
		&cli,
		kong.Name("nyala"),
		kong.Vars{"version": "test"},
		kong.Writers(&output, &output),
		kong.Exit(func(int) {}),
	)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	_, _ = parser.Parse([]string{"--help"})
	help := strings.Join(strings.Fields(output.String()), " ")
	if !strings.Contains(help, "256, or grey") {
		t.Errorf("help is missing the 256 or grey colour mode:\n%s", output.String())
	}
	if strings.Contains(help, "gray") {
		t.Errorf("help advertises the gray alias:\n%s", output.String())
	}
	if strings.Contains(help, "ansi-grey") {
		t.Errorf("help advertises the removed ansi-grey mode:\n%s", output.String())
	}
}

func TestParseColorInvalid(t *testing.T) {
	if _, err := tryParse("--color", "bogus", "example.com"); err == nil {
		t.Errorf("--color bogus: want a parse error, got nil")
	}
}

func TestParseBackendDefault(t *testing.T) {
	cli := parse(t, "example.com")
	if cli.Backend != "auto" {
		t.Errorf("Backend = %q, want %q by default", cli.Backend, "auto")
	}
}

func TestParseBackendOverrides(t *testing.T) {
	for _, mode := range []string{"auto", "block", "kitty", "iterm2", "sixel"} {
		cli := parse(t, "--backend", mode, "example.com")
		if cli.Backend != mode {
			t.Errorf("--backend %s: Backend = %q, want %q", mode, cli.Backend, mode)
		}
	}
}

func TestParseBackendInvalid(t *testing.T) {
	if _, err := tryParse("--backend", "bogus", "example.com"); err == nil {
		t.Errorf("--backend bogus: want a parse error, got nil")
	}
}

// TestParseITerm2Format catches broken --iterm2-format default, enum overrides,
// or acceptance of invalid format names.
func TestParseITerm2Format(t *testing.T) {
	if cli := parse(t, "example.com"); cli.ITerm2Format != "jpeg" {
		t.Errorf("default ITerm2Format = %q, want %q", cli.ITerm2Format, "jpeg")
	}
	for _, format := range []string{"jpeg", "png"} {
		cli := parse(t, "--iterm2-format", format, "example.com")
		if cli.ITerm2Format != format {
			t.Errorf("--iterm2-format %s: ITerm2Format = %q, want %q", format, cli.ITerm2Format, format)
		}
	}
	if _, err := tryParse("--iterm2-format", "webp", "example.com"); err == nil {
		t.Errorf("--iterm2-format webp: want a parse error, got nil")
	}
}

// TestParseLayoutWidthRemoved pins the flag removal: the Block backend derives
// its layout width from the cell-density formula, so --layout-width no longer
// parses.
func TestParseLayoutWidthRemoved(t *testing.T) {
	if _, err := tryParse("--layout-width", "960", "example.com"); err == nil {
		t.Errorf("--layout-width: want an unknown-flag error, got nil")
	}
}

func TestNormaliseURL(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"bare host gains https", "example.com", "https://example.com"},
		{"bare host with path gains https", "example.com/page", "https://example.com/page"},
		{"https kept", "https://example.com", "https://example.com"},
		{"http kept", "http://example.com", "http://example.com"},
		{"file kept", "file:///tmp/page.html", "file:///tmp/page.html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normaliseURL(tc.raw)
			if err != nil {
				t.Fatalf("normaliseURL(%q): unexpected error %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("normaliseURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNormaliseURLUnsupportedScheme(t *testing.T) {
	for _, raw := range []string{"ftp://example.com", "ws://example.com"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := normaliseURL(raw); err == nil {
				t.Errorf("normaliseURL(%q): want an unsupported-scheme error, got nil", raw)
			} else if !strings.Contains(err.Error(), "unsupported URL scheme") {
				t.Errorf("normaliseURL(%q): error = %q, want it to mention the unsupported scheme", raw, err)
			}
		})
	}
}

// TestLocalFilePathNormalisation catches local paths (including spaces and
// special characters) being turned into https:// URLs or failing file://
// escaping, while preserving host-like inputs on https:// and rejecting
// unsupported schemes and multiple URL arguments.
func TestLocalFilePathNormalisation(t *testing.T) {
	root := t.TempDir()
	homeDir := filepath.Join(root, "home")
	workDir := filepath.Join(root, "work")
	subDir := filepath.Join(workDir, "sub")
	for _, dir := range []string{homeDir, subDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}

	const specialName = "report #1%20[v].html"
	writeFixture := func(path string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte("<h1>ok</h1>"), 0o600); err != nil {
			t.Fatalf("write %q: %v", path, err)
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			t.Fatalf("abs %q: %v", path, err)
		}
		return abs
	}

	absSpecial := writeFixture(filepath.Join(subDir, specialName))
	absHome := writeFixture(filepath.Join(homeDir, specialName))
	absParent := writeFixture(filepath.Join(workDir, "parent #1.html"))
	absRelative := writeFixture(filepath.Join(subDir, "plain.html"))

	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Chdir(subDir)

	type localCase struct {
		name           string
		raw            string
		wantAbs        string
		wantEscapedSub []string
	}
	localCases := []localCase{
		{"absolute with special chars", absSpecial, absSpecial, []string{"%20", "%23", "%2520", "%5B", "%5D"}},
		{"home tilde path", "~/" + specialName, absHome, []string{"%20", "%23", "%2520", "%5B", "%5D"}},
		{"dot-slash relative path", "./" + specialName, absSpecial, []string{"%20", "%23", "%2520", "%5B", "%5D"}},
		{"dot-dot-slash relative path", "../parent #1.html", absParent, []string{"%20", "%23"}},
		{"existing bare relative path", "plain.html", absRelative, nil},
	}
	if runtime.GOOS != "windows" {
		const queryName = "report #1?a=b%20[v].html"
		absQuery := writeFixture(filepath.Join(subDir, queryName))
		localCases = append(localCases, localCase{
			name:           "question mark in filename",
			raw:            absQuery,
			wantAbs:        absQuery,
			wantEscapedSub: []string{"%20", "%23", "%3F", "%2520", "%5B", "%5D"},
		})
	}
	for _, tc := range localCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normaliseURL(tc.raw)
			if err != nil {
				t.Fatalf("normaliseURL(%q): unexpected error %v", tc.raw, err)
			}
			if !strings.HasPrefix(got, "file:///") {
				t.Fatalf("normaliseURL(%q) = %q, want file:/// prefix", tc.raw, got)
			}
			for _, esc := range tc.wantEscapedSub {
				if !strings.Contains(got, esc) {
					t.Errorf("normaliseURL(%q) = %q, want escaped sequence %q", tc.raw, got, esc)
				}
			}
			parsed, err := url.Parse(got)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", got, err)
			}
			wantPath := filepath.ToSlash(tc.wantAbs)
			if !strings.HasPrefix(wantPath, "/") {
				wantPath = "/" + wantPath
			}
			if parsed.Scheme != "file" || parsed.Path != wantPath {
				t.Errorf("parsed %q = (%q, %q), want (\"file\", %q)", got, parsed.Scheme, parsed.Path, wantPath)
			}
		})
	}

	hostCases := []struct {
		raw  string
		want string
	}{
		{"example.com", "https://example.com"},
		{"localhost:8080", "https://localhost:8080"},
		{"example.com:8080/path", "https://example.com:8080/path"},
		{"[::1]:8080", "https://[::1]:8080"},
		{"127.0.0.1:3000/page", "https://127.0.0.1:3000/page"},
	}
	for _, tc := range hostCases {
		t.Run("host_"+tc.raw, func(t *testing.T) {
			got, err := normaliseURL(tc.raw)
			if err != nil {
				t.Fatalf("normaliseURL(%q): unexpected error %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("normaliseURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	isolateRemoteEnv(t)
	rejectedSchemes := []string{
		"ftp://example.com",
		"ws://example.com",
		"mailto:user@example.com",
		"javascript:alert(1)",
		"data:text/html,<h1>hi</h1>",
		"about:blank",
		"view-source:https://example.com",
	}
	for _, raw := range rejectedSchemes {
		t.Run("reject_"+raw, func(t *testing.T) {
			if _, err := tryParse(raw); err == nil {
				t.Errorf("tryParse(%q): want unsupported scheme error, got nil", raw)
			} else if !strings.Contains(err.Error(), "unsupported URL scheme") {
				t.Errorf("tryParse(%q): err = %q, want unsupported URL scheme", raw, err)
			}
			if err := Run(CLI{Open: OpenCmd{URL: raw}}, "dev", nil); err == nil {
				t.Errorf("Run(%q): want unsupported scheme error, got nil", raw)
			} else if !strings.Contains(err.Error(), "unsupported URL scheme") {
				t.Errorf("Run(%q): err = %q, want unsupported URL scheme", raw, err)
			}
		})
	}

	t.Run("reject_multiple_urls", func(t *testing.T) {
		if _, err := tryParse("example.com", "https://example.org"); err == nil {
			t.Fatal("tryParse with two URLs: want error, got nil")
		} else if !strings.Contains(err.Error(), "single URL") {
			t.Errorf("tryParse with two URLs: err = %q, want single-URL error", err)
		}
		if err := Run(CLI{Open: OpenCmd{URL: "example.com", ExtraURLs: []string{"https://example.org"}}}, "dev", nil); err == nil {
			t.Fatal("Run with ExtraURLs: want error, got nil")
		} else if !strings.Contains(err.Error(), "single URL") {
			t.Errorf("Run with ExtraURLs: err = %q, want single-URL error", err)
		}

		var cli CLI
		var out bytes.Buffer
		parser, err := kong.New(
			&cli,
			kong.Name("nyala"),
			kong.Vars{"version": "test"},
			kong.Help(HelpPrinter),
			kong.Writers(&out, &out),
			kong.Exit(func(int) {}),
		)
		if err != nil {
			t.Fatalf("kong.New: %v", err)
		}
		for _, helpArgs := range [][]string{
			{"--help"},
			{"example.com", "--help"},
			{"--target", "ABC123", "--help"},
		} {
			out.Reset()
			_, _ = parser.Parse(helpArgs)
			help := out.String()
			if !strings.Contains(help, "<url>") {
				t.Errorf("help for %v missing <url>:\n%s", helpArgs, help)
			}
			if strings.Contains(help, "extra-ur") || strings.Contains(help, "extra-urls") {
				t.Errorf("help for %v leaked hidden positional arg:\n%s", helpArgs, help)
			}
		}
	})
}

// TestRunValidURLPassesValidation asserts a valid URL passes normalisation and
// reaches the viewer, which rejects a non-terminal tty before any browser
// launches. A pipe read end is not a terminal, so Run returns the not-a-terminal
// error rather than a scheme error, proving the URL validated and no Chromium
// started.
func TestRunValidURLPassesValidation(t *testing.T) {
	for _, raw := range []string{"example.com", "https://example.com", "http://example.com", "file:///tmp/page.html"} {
		t.Run(raw, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("os.Pipe: %v", err)
			}
			defer r.Close()
			defer w.Close()
			err = Run(CLI{Open: OpenCmd{URL: raw}}, "dev", r)
			if err == nil {
				t.Fatalf("Run(%q): want the not-a-terminal error, got nil", raw)
			}
			if strings.Contains(err.Error(), "unsupported URL scheme") {
				t.Errorf("Run(%q): err = %v, want it past URL validation", raw, err)
			}
			if !strings.Contains(err.Error(), "not a terminal") {
				t.Errorf("Run(%q): err = %v, want the not-a-terminal guard", raw, err)
			}
		})
	}
}

func TestRunPrivateBypassesProfileResolution(t *testing.T) {
	t.Setenv("NYALA_PROFILE", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	err = Run(CLI{Open: OpenCmd{URL: "example.com"}, Private: true}, "dev", r)
	if err == nil || !strings.Contains(err.Error(), "not a terminal") {
		t.Fatalf("private Run error = %v, want the viewer's not-a-terminal error", err)
	}
}

func TestRunPrivateLeavesConfiguredProfileAbsent(t *testing.T) {
	profileDir := filepath.Join(t.TempDir(), "watched-profile")
	t.Setenv("NYALA_PROFILE", profileDir)

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	defer r.Close()
	defer w.Close()
	err = Run(CLI{Open: OpenCmd{URL: "example.com"}, Private: true}, "dev", r)
	if err == nil || !strings.Contains(err.Error(), "not a terminal") {
		t.Fatalf("private Run error = %v, want the viewer's not-a-terminal error", err)
	}
	if _, statErr := os.Stat(profileDir); !os.IsNotExist(statErr) {
		t.Fatalf("private Run profile Stat error = %v, want path absent", statErr)
	}
}

// TestRunInvalidURLReturnsSchemeError asserts an unsupported scheme is rejected
// before the viewer runs, so Run returns the scheme error and never reaches the
// tty guard or a browser launch.
func TestRunInvalidURLReturnsSchemeError(t *testing.T) {
	err := Run(CLI{Open: OpenCmd{URL: "ftp://example.com"}}, "dev", nil)
	if err == nil {
		t.Fatalf("Run(ftp): want an error, got nil")
	}
	if !strings.Contains(err.Error(), "unsupported URL scheme") {
		t.Errorf("Run(ftp): error = %q, want it to mention the unsupported scheme", err)
	}
}

// TestEngineKeyMapsPseudoCodes pins the viewer-to-engine key mapping: the two
// pseudo-codes become a modified stroke of a real key, and every other code
// passes through untouched. The modifier is the whole meaning here, so a lost
// bit would turn Shift+Tab into Tab and select-all into a keypress on the letter
// a.
func TestEngineKeyMapsPseudoCodes(t *testing.T) {
	cases := []struct {
		code string
		want engine.Key
	}{
		{"ShiftTab", engine.Key{Code: "Tab", Mod: 8}},
		{"SelectAll", engine.Key{Code: "KeyA", Mod: 2}},
		{"Tab", engine.Key{Code: "Tab"}},
		{"ArrowDown", engine.Key{Code: "ArrowDown"}},
	}
	for _, c := range cases {
		if got := engineKey(c.code); got != c.want {
			t.Errorf("engineKey(%q) = %+v, want %+v", c.code, got, c.want)
		}
	}
}

// TestMouseActionMapping walks every viewer mouse action and pins the engine
// action it becomes. The mapping ends in a default arm that answers Press, so a
// missing case would not fail to compile: it would quietly turn a release, a
// wheel step, or a hover into a button press on the page.
func TestMouseActionMapping(t *testing.T) {
	cases := []struct {
		name string
		in   viewer.MouseAction
		want engine.MouseAction
	}{
		{"press", viewer.MouseActionPress, engine.MouseActionPress},
		{"release", viewer.MouseActionRelease, engine.MouseActionRelease},
		{"wheel", viewer.MouseActionWheel, engine.MouseActionWheel},
		{"move", viewer.MouseActionMove, engine.MouseActionMove},
	}
	for _, c := range cases {
		if got := mouseAction(c.in); got != c.want {
			t.Errorf("mouseAction(%s) = %d, want %d", c.name, got, c.want)
		}
	}
}

// TestMouseButtonMapping walks every viewer mouse button and pins the engine
// button it becomes. The mapping ends in a default arm that answers Left, so a
// missing case would silently forge a held left button; that is the whole
// meaning of the no-button hover value, which must survive as None or Chromium
// reads the motion as a drag. Back and Forward map to Left through that default
// on purpose: the viewer takes both as history navigation and never forwards
// them, so the two rows pin the safety net rather than a live route.
func TestMouseButtonMapping(t *testing.T) {
	cases := []struct {
		name string
		in   viewer.MouseButton
		want engine.MouseButton
	}{
		{"left", viewer.MouseButtonLeft, engine.MouseButtonLeft},
		{"middle", viewer.MouseButtonMiddle, engine.MouseButtonMiddle},
		{"right", viewer.MouseButtonRight, engine.MouseButtonRight},
		{"back", viewer.MouseButtonBack, engine.MouseButtonLeft},
		{"forward", viewer.MouseButtonForward, engine.MouseButtonLeft},
		{"none", viewer.MouseButtonNone, engine.MouseButtonNone},
	}
	for _, c := range cases {
		if got := mouseButton(c.in); got != c.want {
			t.Errorf("mouseButton(%s) = %d, want %d", c.name, got, c.want)
		}
	}
}

// TestSendMouseCarriesHover pins the whole hover event across the adapter: the
// action, the no-button value, the modifiers, and the cell all arrive intact.
// The engine records nothing a test can read back, and SendMouse returns before
// the CDP dispatch when no browser context exists, so the assertion is built
// from the same mapping the adapter applies field by field; running the real
// adapter over a browserless engine beside it proves a hover reaches SendMouse
// and returns rather than panicking on the nil context.
func TestSendMouseCarriesHover(t *testing.T) {
	hover := viewer.MouseEvent{
		Action: viewer.MouseActionMove,
		Button: viewer.MouseButtonNone,
		Mod:    8, // CDP Shift.
		Col:    12,
		Row:    5,
	}
	want := engine.MouseEvent{
		Action: engine.MouseActionMove,
		Button: engine.MouseButtonNone,
		Mod:    8,
		Col:    12,
		Row:    5,
	}
	got := engine.MouseEvent{
		Action:  mouseAction(hover.Action),
		Button:  mouseButton(hover.Button),
		Mod:     hover.Mod,
		Col:     hover.Col,
		Row:     hover.Row,
		WheelDX: hover.WheelDX,
		WheelDY: hover.WheelDY,
	}
	if got != want {
		t.Errorf("hover mapping = %+v, want %+v", got, want)
	}
	engineAdapter{ChromiumEngine: engine.New("")}.SendMouse(hover)
}

// TestTargetsRejectsPrivate guards the CLI contract and profile boundary:
// disposable --private profiles are excluded from nyala targets, so both parse
// orders and direct RunTargets calls must reject --private rather than silently
// exposing the persistent profile's live CDP endpoints.
func TestTargetsRejectsPrivate(t *testing.T) {
	isolateRemoteEnv(t)
	for _, args := range [][]string{
		{"targets", "--private"},
		{"--private", "targets"},
		{"targets", "--json", "--private"},
	} {
		if _, err := tryParse(args...); err == nil {
			t.Errorf("tryParse(%v): want error rejecting --private, got nil", args)
		} else if !strings.Contains(err.Error(), "--private") {
			t.Errorf("tryParse(%v): error = %q, want it to mention --private", args, err)
		}
	}

	var out bytes.Buffer
	err := RunTargets(t.Context(), CLI{Private: true, Profile: t.TempDir()}, &out)
	if err == nil {
		t.Fatalf("RunTargets with Private=true: want error, got nil (output: %q)", out.String())
	}
	if !strings.Contains(err.Error(), "--private") {
		t.Errorf("RunTargets with Private=true: error = %q, want it to mention --private", err)
	}
	if out.Len() != 0 {
		t.Errorf("RunTargets with Private=true: wrote %q, want empty output", out.String())
	}
}

// TestWriteTargetsSanitisesTerminalOutput guards the terminal output boundary
// against page-controlled ANSI/OSC escape sequences, C0/DEL/C1 and Unicode
// bidirectional controls, and injected newlines forging extra lines in
// plain-text targets output, while keeping --json data faithful for CDP
// clients.
func TestWriteTargetsSanitisesTerminalOutput(t *testing.T) {
	live := engine.LiveTargets{
		Profile:             "/tmp/profile\x1b[31m\nspoof",
		BrowserWebSocketURL: "ws://127.0.0.1:9222/devtools/browser/\x1b]0;pwn\x07abc",
		Targets: []engine.Target{
			{
				ID:                   "ID\x7f\u009b1",
				Title:                "\x1b]52;c;cHdu\x1b\\Safe\x1b[2J \u202eTitle\r\n  URL:   https://evil.example",
				URL:                  "https://example.com/\x1b]8;;https://evil.example\x07page\x07",
				WebSocketDebuggerURL: "ws://127.0.0.1:9222/devtools/page/1\x00",
			},
		},
	}

	var textOut bytes.Buffer
	if err := writeTargets(&textOut, live, false); err != nil {
		t.Fatalf("writeTargets(text): %v", err)
	}
	wantText := strings.Join([]string{
		"Profile: /tmp/profilespoof",
		"Browser: ws://127.0.0.1:9222/devtools/browser/abc",
		"Target: ID1",
		"  Title: Safe Title  URL:   https://evil.example",
		"  URL:   https://example.com/page",
		"  WS:    ws://127.0.0.1:9222/devtools/page/1",
	}, "\n") + "\n"
	if got := textOut.String(); got != wantText {
		t.Errorf("plain-text output =\n%q\nwant:\n%q", got, wantText)
	}
	for _, r := range textOut.String() {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			t.Errorf("plain-text output contains control rune %U", r)
		}
	}

	var noBrowserOut bytes.Buffer
	noBrowser := engine.LiveTargets{
		Profile: "/tmp/p\xc2\x1b[31m\nspoof",
		Targets: []engine.Target{},
	}
	if err := writeTargets(&noBrowserOut, noBrowser, false); err != nil {
		t.Fatalf("writeTargets(no browser): %v", err)
	}
	if got, want := noBrowserOut.String(), "No live browser for profile /tmp/p[31mspoof\n"; got != want {
		t.Errorf("no-browser output = %q, want %q", got, want)
	}

	var jsonOut bytes.Buffer
	if err := writeTargets(&jsonOut, live, true); err != nil {
		t.Fatalf("writeTargets(json): %v", err)
	}
	if bytes.ContainsRune(jsonOut.Bytes(), '\x1b') {
		t.Errorf("json output contains raw ESC byte: %q", jsonOut.String())
	}
	var decoded engine.LiveTargets
	if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded.Profile != live.Profile || decoded.BrowserWebSocketURL != live.BrowserWebSocketURL ||
		len(decoded.Targets) != 1 || decoded.Targets[0] != live.Targets[0] {
		t.Errorf("json round-trip = %+v, want %+v", decoded, live)
	}
}

// TestSSHFlagValidation covers T1: guards the CLI boundary against combining
// --ssh with --remote-debugging-url (flag or NYALA_REMOTE_DEBUGGING_URL),
// invalid SSH targets that could inject SSH options or traverse profile paths,
// and combining --ssh with nyala targets.
func TestSSHFlagValidation(t *testing.T) {
	t.Run("valid_targets_parse", func(t *testing.T) {
		for _, target := range []string{"devbox", "alice@dev.example.com", "alice@[::1]"} {
			cli := parse(t, "--ssh", target, "http://localhost:3000")
			if cli.SSH != target {
				t.Errorf("--ssh %q: SSH = %q, want %q", target, cli.SSH, target)
			}
		}
	})

	t.Run("rejects_remote_debugging_url_flag_and_env", func(t *testing.T) {
		const endpoint = "http://127.0.0.1:9222"

		isolateRemoteEnv(t)
		if _, err := tryParse("--ssh", "devbox", "--remote-debugging-url", endpoint, "http://localhost:3000"); err == nil {
			t.Fatal("parse with --ssh and --remote-debugging-url: want error, got nil")
		} else if !strings.Contains(err.Error(), "--ssh") || !strings.Contains(err.Error(), "does not launch Chromium") {
			t.Errorf("parse with --ssh and --remote-debugging-url: error = %q", err)
		}

		t.Setenv("NYALA_REMOTE_DEBUGGING_URL", endpoint)
		if _, err := tryParse("--ssh", "devbox", "http://localhost:3000"); err == nil {
			t.Fatal("parse with --ssh and NYALA_REMOTE_DEBUGGING_URL: want error, got nil")
		} else if !strings.Contains(err.Error(), "--ssh") || !strings.Contains(err.Error(), "does not launch Chromium") {
			t.Errorf("parse with --ssh and NYALA_REMOTE_DEBUGGING_URL: error = %q", err)
		}

		err := Run(CLI{
			Open:               OpenCmd{URL: "http://localhost:3000"},
			SSH:                "devbox",
			RemoteDebuggingURL: endpoint,
		}, "dev", nil)
		if err == nil {
			t.Fatal("Run with --ssh and --remote-debugging-url: want error, got nil")
		}
		if !strings.Contains(err.Error(), "--ssh") || !strings.Contains(err.Error(), "--remote-debugging-url") {
			t.Errorf("Run conflict error = %q, want both flags mentioned", err)
		}
	})

	t.Run("rejects_invalid_targets", func(t *testing.T) {
		isolateRemoteEnv(t)
		invalid := []string{
			"-oProxyCommand=id",
			"alice@-evil",
			"dev box",
			"dev\tbox",
			"dev\nbox",
			"dev\x00box",
			"../devbox",
			"a/b",
			`a\b`,
			".",
			"..",
			"alice@.",
			"alice@..",
			"a@b@c",
			"@devbox",
			"alice@",
		}
		for _, target := range invalid {
			if _, err := tryParse("--ssh="+target, "http://localhost:3000"); err == nil {
				t.Errorf("tryParse(--ssh=%q): want error, got nil", target)
			} else if !strings.Contains(err.Error(), "invalid --ssh target") {
				t.Errorf("tryParse(--ssh=%q): error = %q, want invalid --ssh target", target, err)
			}
			if err := Run(CLI{Open: OpenCmd{URL: "http://localhost:3000"}, SSH: target}, "dev", nil); err == nil {
				t.Errorf("Run(SSH=%q): want error, got nil", target)
			} else if !strings.Contains(err.Error(), "invalid --ssh target") {
				t.Errorf("Run(SSH=%q): error = %q, want invalid --ssh target", target, err)
			}
		}
	})

	t.Run("rejects_targets_subcommand", func(t *testing.T) {
		isolateRemoteEnv(t)
		for _, args := range [][]string{
			{"targets", "--ssh", "devbox"},
			{"--ssh", "devbox", "targets"},
			{"targets", "--json", "--ssh", "devbox"},
		} {
			if _, err := tryParse(args...); err == nil {
				t.Errorf("tryParse(%v): want error rejecting --ssh, got nil", args)
			} else if !strings.Contains(err.Error(), "--ssh") {
				t.Errorf("tryParse(%v): error = %q, want it to mention --ssh", args, err)
			}
		}

		var out bytes.Buffer
		err := RunTargets(t.Context(), CLI{SSH: "devbox"}, &out)
		if err == nil {
			t.Fatalf("RunTargets with SSH set: want error, got nil (output: %q)", out.String())
		}
		if !strings.Contains(err.Error(), "--ssh") {
			t.Errorf("RunTargets with SSH set: error = %q, want it to mention --ssh", err)
		}
		if out.Len() != 0 {
			t.Errorf("RunTargets with SSH set: wrote %q, want empty output", out.String())
		}
	})
}

// TestEngineAdapterCloseRunsTeardownCallback guards tunnel teardown through
// viewer.Stream's deferred eng.Close and handleFatalSignal paths.
func TestEngineAdapterCloseRunsTeardownCallback(t *testing.T) {
	called := 0
	wantErr := errors.New("tunnel exit failed")
	adapter := engineAdapter{
		ChromiumEngine: engine.New(""),
		onClose: func() error {
			called++
			return wantErr
		},
	}
	err := adapter.Close()
	if called != 1 {
		t.Errorf("onClose calls = %d, want 1", called)
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("Close() error = %v, want %v", err, wantErr)
	}
}

// TestWatchStartupSignalHandoff catches both signal-handoff defects around SSH
// tunnel startup: a signal racing startup completion must cancel the startup
// context and remain visible to the caller instead of being swallowed, and a
// clean startup must leave the fatal channel open and armed for viewer handoff.
func TestWatchStartupSignalHandoff(t *testing.T) {
	t.Run("signal_cancels_and_is_retained", func(t *testing.T) {
		fatal := make(chan os.Signal, 1)
		startCtx, finishStartup := watchStartupSignal(fatal)

		fatal <- os.Interrupt
		select {
		case <-startCtx.Done():
		case <-time.After(time.Second):
			t.Fatal("startCtx was not cancelled after fatal signal")
		}

		sig, signalled := finishStartup()
		if !signalled || sig != os.Interrupt {
			t.Fatalf("finishStartup() = (%v, %v), want (%v, true)", sig, signalled, os.Interrupt)
		}
	})

	t.Run("clean_startup_leaves_fatal_armed", func(t *testing.T) {
		fatal := make(chan os.Signal, 1)
		_, finishStartup := watchStartupSignal(fatal)

		sig, signalled := finishStartup()
		if signalled || sig != nil {
			t.Fatalf("finishStartup() = (%v, %v), want (nil, false)", sig, signalled)
		}

		fatal <- os.Interrupt
		select {
		case got := <-fatal:
			if got != os.Interrupt {
				t.Fatalf("post-handoff signal = %v, want %v", got, os.Interrupt)
			}
		case <-time.After(time.Second):
			t.Fatal("fatal channel lost post-handoff signal")
		}
	})
}

// TestTargetAndMuxTabsFlagValidation guards the Layer 2 Kong CLI grammar and
// validation boundaries: --target <id> parses without a positional <url>,
// literal "open" parses as a URL rather than a reserved subcommand, missing
// both <url> and --target is rejected, --target combined with <url>, --private,
// --ssh, --remote-debugging-url, or targets is rejected, NYALA_MUX_TABS and
// --mux-tabs are ignored on targets, unsafe target IDs are rejected, and
// propagated mux flags include only explicit non-default values.
func TestTargetAndMuxTabsFlagValidation(t *testing.T) {
	t.Run("target_parses_without_url", func(t *testing.T) {
		cli := parse(t, "--target", "TARGET_ID-123", "--mux-tabs")
		if cli.Target != "TARGET_ID-123" {
			t.Fatalf("Target = %q, want TARGET_ID-123", cli.Target)
		}
		if cli.Open.URL != "" {
			t.Fatalf("Open.URL = %q, want empty", cli.Open.URL)
		}
		if !cli.MuxTabs {
			t.Fatal("MuxTabs = false, want true")
		}
	})

	t.Run("open_is_not_reserved_subcommand", func(t *testing.T) {
		cli := parse(t, "open")
		if cli.Open.URL != "open" {
			t.Fatalf("Open.URL = %q, want %q", cli.Open.URL, "open")
		}
	})

	t.Run("mux_tabs_env_parses", func(t *testing.T) {
		isolateRemoteEnv(t)
		t.Setenv("NYALA_MUX_TABS", "1")
		cli, err := tryParse("example.com")
		if err != nil {
			t.Fatalf("parse with NYALA_MUX_TABS=1: %v", err)
		}
		if !cli.MuxTabs {
			t.Fatal("NYALA_MUX_TABS=1: MuxTabs = false, want true")
		}
	})

	t.Run("rejects_missing_url_and_target", func(t *testing.T) {
		isolateRemoteEnv(t)
		if _, err := tryParse(); err == nil {
			t.Fatal("tryParse() with no url and no --target: want error, got nil")
		}
		if err := Run(CLI{}, "dev", nil); err == nil {
			t.Fatal("Run with empty URL and Target: want error, got nil")
		}
	})

	t.Run("rejects_target_conflicts", func(t *testing.T) {
		isolateRemoteEnv(t)
		cases := []struct {
			name string
			args []string
			cli  CLI
			want string
		}{
			{
				name: "with_url",
				args: []string{"--target", "ABC123", "example.com"},
				cli:  CLI{Target: "ABC123", Open: OpenCmd{URL: "example.com"}},
				want: "--target",
			},
			{
				name: "with_private",
				args: []string{"--target", "ABC123", "--private"},
				cli:  CLI{Target: "ABC123", Private: true},
				want: "--private",
			},
			{
				name: "with_ssh",
				args: []string{"--target", "ABC123", "--ssh", "devbox"},
				cli:  CLI{Target: "ABC123", SSH: "devbox"},
				want: "--ssh",
			},
			{
				name: "with_remote_debugging_url",
				args: []string{"--target", "ABC123", "--remote-debugging-url", "http://127.0.0.1:9222"},
				cli:  CLI{Target: "ABC123", RemoteDebuggingURL: "http://127.0.0.1:9222"},
				want: "--remote-debugging-url",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := tryParse(tc.args...); err == nil {
					t.Errorf("tryParse(%v): want error, got nil", tc.args)
				} else if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("tryParse(%v): error = %q, want %q", tc.args, err, tc.want)
				}
				if err := Run(tc.cli, "dev", nil); err == nil {
					t.Errorf("Run(%+v): want error, got nil", tc.cli)
				} else if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("Run(%+v): error = %q, want %q", tc.cli, err, tc.want)
				}
			})
		}

		// Also verify NYALA_REMOTE_DEBUGGING_URL env conflict with --target.
		t.Setenv("NYALA_REMOTE_DEBUGGING_URL", "http://127.0.0.1:9222")
		if _, err := tryParse("--target", "ABC123"); err == nil {
			t.Fatal("tryParse(--target with NYALA_REMOTE_DEBUGGING_URL): want error, got nil")
		}
	})

	t.Run("rejects_target_with_targets_subcommand", func(t *testing.T) {
		isolateRemoteEnv(t)
		for _, args := range [][]string{
			{"targets", "--target", "ABC123"},
			{"--target", "ABC123", "targets"},
		} {
			if _, err := tryParse(args...); err == nil {
				t.Errorf("tryParse(%v): want error, got nil", args)
			} else if !strings.Contains(err.Error(), "--target") {
				t.Errorf("tryParse(%v): error = %q, want --target", args, err)
			}
		}

		var out bytes.Buffer
		if err := RunTargets(t.Context(), CLI{Target: "ABC123"}, &out); err == nil || !strings.Contains(err.Error(), "--target") {
			t.Errorf("RunTargets(Target): err = %v, want --target rejection", err)
		}
	})

	t.Run("targets_ignores_mux_tabs_env_and_flag", func(t *testing.T) {
		isolateRemoteEnv(t)
		t.Setenv("NYALA_MUX_TABS", "1")
		for _, args := range [][]string{
			{"targets"},
			{"targets", "--json"},
			{"--profile", "/tmp/profile", "targets"},
			{"targets", "--mux-tabs"},
			{"--mux-tabs", "targets"},
		} {
			cli, err := tryParse(args...)
			if err != nil {
				t.Fatalf("tryParse(%v) with NYALA_MUX_TABS=1: %v", args, err)
			}
			if !cli.MuxTabs {
				t.Errorf("tryParse(%v) with NYALA_MUX_TABS=1: MuxTabs = false, want true", args)
			}
		}

		var out bytes.Buffer
		profileDir := filepath.Join(t.TempDir(), "absent-profile")
		if err := RunTargets(t.Context(), CLI{Profile: profileDir, MuxTabs: true}, &out); err != nil {
			t.Fatalf("RunTargets(MuxTabs=true): %v", err)
		}
		if !strings.Contains(out.String(), "No live browser for profile") {
			t.Errorf("RunTargets(MuxTabs=true) output = %q, want no-live-browser message", out.String())
		}
	})

	t.Run("rejects_invalid_target_ids", func(t *testing.T) {
		isolateRemoteEnv(t)
		invalid := []string{
			"bad id",
			"bad/id",
			"../id",
			"id;rm",
			"id$HOME",
			"id'quote",
			"id\nnewline",
			strings.Repeat("A", maxTargetIDLen+1),
		}
		for _, id := range invalid {
			if _, err := tryParse("--target=" + id); err == nil {
				t.Errorf("tryParse(--target=%q): want error, got nil", id)
			} else if !strings.Contains(err.Error(), "invalid --target") {
				t.Errorf("tryParse(--target=%q): err = %q, want invalid --target", id, err)
			}
			if err := Run(CLI{Target: id}, "dev", nil); err == nil {
				t.Errorf("Run(Target=%q): want error, got nil", id)
			} else if !strings.Contains(err.Error(), "invalid --target") {
				t.Errorf("Run(Target=%q): err = %q, want invalid --target", id, err)
			}
		}
	})

	t.Run("propagated_mux_flags", func(t *testing.T) {
		defaults := CLI{
			Color:          "auto",
			Backend:        "auto",
			Blocks:         "auto",
			KittyTransport: "auto",
			ITerm2Format:   "jpeg",
			MuxTabs:        true,
		}
		if got := propagatedMuxFlags(defaults); strings.Join(got, " ") != "--mux-tabs" {
			t.Fatalf("propagatedMuxFlags(defaults) = %v, want [--mux-tabs]", got)
		}
		explicit := CLI{
			Profile:        "/tmp/my profile",
			Browser:        "/usr/bin/chromium",
			Backend:        "block",
			Blocks:         "quadrant",
			Color:          "256",
			KittyTransport: "direct",
			ITerm2Format:   "png",
			MuxTabs:        true,
		}
		want := []string{
			"--profile", "/tmp/my profile",
			"--browser", "/usr/bin/chromium",
			"--backend", "block",
			"--blocks", "quadrant",
			"--color", "256",
			"--kitty-transport", "direct",
			"--iterm2-format", "png",
			"--mux-tabs",
		}
		got := propagatedMuxFlags(explicit)
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("propagatedMuxFlags(explicit) = %v, want %v", got, want)
		}
	})
}
