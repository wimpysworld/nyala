package viewer

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestConfigureTmuxKitty(t *testing.T) {
	t.Setenv("NYALA_TMUX_KITTY", "1")
	t.Setenv("STY", "")
	t.Setenv("HERDR_ENV", "")
	t.Setenv("ZELLIJ", "")
	if err := os.Unsetenv("ZELLIJ"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, option, limit, transport string
		unverified, fallback, multiple bool
		queryError, optOut             bool
		probeOK, probeAnswered         bool
		want, wantPending, wantProbe   bool
	}{
		{name: "verified visible passthrough", option: "on", limit: "1048576", probeOK: true, probeAnswered: true, want: true, wantProbe: true},
		{name: "eligible unanswered probe arms pending", option: "on", limit: "1048576", probeOK: false, probeAnswered: false, wantPending: true, wantProbe: true},
		{name: "explicit error reply does not arm pending", option: "on", limit: "1048576", probeOK: false, probeAnswered: true, wantPending: false, wantProbe: true},
		{name: "without opt-in", option: "on", limit: "1048576", probeOK: true, probeAnswered: true, optOut: true},
		{name: "disabled", option: "off", probeOK: true, probeAnswered: true},
		{name: "hidden pane passthrough", option: "all", probeOK: true, probeAnswered: true},
		{name: "unknown pane", unverified: true, probeOK: true, probeAnswered: true},
		{name: "fallback geometry", fallback: true, probeOK: true, probeAnswered: true},
		{name: "multiple clients", multiple: true, probeOK: true, probeAnswered: true},
		{name: "unreadable option", queryError: true, probeOK: true, probeAnswered: true},
		{name: "unknown ceiling", option: "on", probeOK: true, probeAnswered: true},
		{name: "ceiling too small for continuation", option: "on", limit: "4096", probeOK: true, probeAnswered: true},
		{name: "shared memory requested", option: "on", limit: "1048576", transport: "shm", probeOK: true, probeAnswered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.optOut {
				t.Setenv("NYALA_TMUX_KITTY", "0")
			}
			session := tmuxSession{paneID: "%4", clients: []tmuxClient{{termName: "xterm-kitty", features: "RGB", utf8: true}}}
			if tc.multiple {
				session.clients = append(session.clients, tmuxClient{termName: "xterm-ghostty"})
			}
			session.query = func(args ...string) (string, error) {
				switch strings.Join(args, " ") {
				case "show-options -Apqv -t %4 allow-passthrough":
					if tc.queryError {
						return "", errors.New("tmux option unavailable")
					}
					return tc.option, nil
				case "show-options -sv input-buffer-size":
					return tc.limit, nil
				default:
					t.Fatalf("unexpected tmux query: %q", args)
					return "", nil
				}
			}
			st := State{Cols: 80, Rows: 24}
			probeCalls := 0
			got := configureTmuxKitty(&st, session, !tc.unverified, "tmux 3.8", !tc.fallback, tc.transport, func() (bool, bool) {
				probeCalls++
				return tc.probeOK, tc.probeAnswered
			})
			if got != tc.want || st.kittyTmux != tc.want || st.tmuxKittyProbePending != tc.wantPending {
				t.Fatalf("enable = %t, kittyTmux = %t, pending = %t; want enable=%t pending=%t",
					got, st.kittyTmux, st.tmuxKittyProbePending, tc.want, tc.wantPending)
			}
			wantCalls := 0
			if tc.wantProbe {
				wantCalls = 1
			}
			if probeCalls != wantCalls {
				t.Fatalf("probe calls = %d, want %d", probeCalls, wantCalls)
			}
			if got && st.kittyTransport != KittyTransportDirect {
				t.Fatalf("transport = %q, want direct", st.kittyTransport)
			}
		})
	}
}

func TestTmuxKittyRefusesKnownNestedClients(t *testing.T) {
	session := tmuxSession{clients: []tmuxClient{{termName: "xterm-kitty", features: "RGB", utf8: true}}}
	if !tmuxKittyClientOK(session, nil) {
		t.Fatal("direct Kitty client refused")
	}
	for _, marker := range []string{"STY=outer", "ZELLIJ=0", "HERDR_ENV=1"} {
		if tmuxKittyClientOK(session, []string{marker}) {
			t.Errorf("nested marker accepted: %s", marker)
		}
	}
	for _, name := range []string{"tmux-256color", "screen-256color"} {
		session.clients[0].termName = name
		if tmuxKittyClientOK(session, nil) {
			t.Errorf("nested terminal accepted: %s", name)
		}
	}
	session.clients[0] = tmuxClient{termName: "xterm-kitty", utf8: true}
	if tmuxKittyClientOK(session, nil) {
		t.Error("client without truecolour accepted")
	}
	session.clients[0] = tmuxClient{termName: "xterm-kitty", features: "RGB"}
	if tmuxKittyClientOK(session, nil) {
		t.Error("client without UTF-8 accepted")
	}
}
