package viewer

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"testing"
)

type recordedMuxCall struct {
	name string
	args []string
}

// TestMuxHandoffArgvAndFallback guards the bare-CLI multiplexer hand-off
// contract: exact argv construction for tmux, Zellij, and Herdr (including
// POSIX single quoting of spaces, quotes, and shell metacharacters), Herdr
// Step 2 cleanup via herdr tab close, and clean fallback errors when outside a
// multiplexer, when the CLI is absent, or when the CLI fails.
func TestMuxHandoffArgvAndFallback(t *testing.T) {
	trickyProfile := `/tmp/my 'profile' $HOME $(id);echo|cat`
	propagated := []string{
		"--profile", trickyProfile,
		"--backend", "block",
		"--mux-tabs",
	}

	t.Run("tmux_argv", func(t *testing.T) {
		var calls []recordedMuxCall
		h := &MuxHandoff{
			mux:             muxTmux,
			exePath:         "/usr/local/bin/nyala",
			propagatedFlags: propagated,
			runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("tmux runner context missing deadline")
				}
				calls = append(calls, recordedMuxCall{name: name, args: append([]string(nil), args...)})
				return nil, nil
			},
		}
		if !h.Available() {
			t.Fatal("tmux hand-off reported Available() = false")
		}
		if err := h.OpenTarget("TARGET_123"); err != nil {
			t.Fatalf("OpenTarget: %v", err)
		}
		want := []recordedMuxCall{{
			name: "tmux",
			args: []string{
				"new-window", "--",
				"/usr/local/bin/nyala", "--target", "TARGET_123",
				"--profile", trickyProfile,
				"--backend", "block",
				"--mux-tabs",
			},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("tmux calls =\n%#v\nwant:\n%#v", calls, want)
		}
	})

	t.Run("zellij_argv", func(t *testing.T) {
		var calls []recordedMuxCall
		h := &MuxHandoff{
			mux:             muxZellij,
			exePath:         "/usr/local/bin/nyala",
			propagatedFlags: propagated,
			runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("zellij runner context missing deadline")
				}
				calls = append(calls, recordedMuxCall{name: name, args: append([]string(nil), args...)})
				return nil, nil
			},
		}
		if !h.Available() {
			t.Fatal("zellij hand-off reported Available() = false")
		}
		if err := h.OpenTarget("TARGET_456"); err != nil {
			t.Fatalf("OpenTarget: %v", err)
		}
		want := []recordedMuxCall{{
			name: "zellij",
			args: []string{
				"action", "new-tab", "--close-on-exit", "--",
				"/usr/local/bin/nyala", "--target", "TARGET_456",
				"--profile", trickyProfile,
				"--backend", "block",
				"--mux-tabs",
			},
		}}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("zellij calls =\n%#v\nwant:\n%#v", calls, want)
		}
	})

	t.Run("herdr_argv_and_posix_quoting", func(t *testing.T) {
		var calls []recordedMuxCall
		h := &MuxHandoff{
			mux:             muxHerdr,
			exePath:         "/opt/my tools/nyala",
			propagatedFlags: propagated,
			herdrWorkspace:  "w1",
			runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("herdr runner context missing deadline")
				}
				calls = append(calls, recordedMuxCall{name: name, args: append([]string(nil), args...)})
				if len(args) >= 2 && args[0] == "tab" && args[1] == "create" {
					return []byte(`{"result":{"tab":{"tab_id":"w1:t9"},"root_pane":{"pane_id":"w1:p9"}}}`), nil
				}
				return []byte(`{"ok":true}`), nil
			},
		}
		if !h.Available() {
			t.Fatal("herdr hand-off reported Available() = false")
		}
		if err := h.OpenTarget("TARGET_789"); err != nil {
			t.Fatalf("OpenTarget: %v", err)
		}
		wantCmd := `exec '/opt/my tools/nyala' '--target' 'TARGET_789' '--profile' '/tmp/my '\''profile'\'' $HOME $(id);echo|cat' '--backend' 'block' '--mux-tabs'`
		want := []recordedMuxCall{
			{
				name: "herdr",
				args: []string{"tab", "create", "--workspace", "w1", "--focus"},
			},
			{
				name: "herdr",
				args: []string{"pane", "run", "w1:p9", wantCmd},
			},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("herdr calls =\n%#v\nwant:\n%#v", calls, want)
		}
	})

	t.Run("herdr_without_workspace_id", func(t *testing.T) {
		var calls []recordedMuxCall
		h := &MuxHandoff{
			mux:     muxHerdr,
			exePath: "/usr/bin/nyala",
			runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				calls = append(calls, recordedMuxCall{name: name, args: append([]string(nil), args...)})
				if len(args) >= 2 && args[0] == "tab" && args[1] == "create" {
					return []byte(`{"result":{"tab":{"tab_id":"w2:t1"},"root_pane":{"pane_id":"w2:p1"}}}`), nil
				}
				return nil, nil
			},
		}
		if err := h.OpenTarget("T1"); err != nil {
			t.Fatalf("OpenTarget: %v", err)
		}
		if !reflect.DeepEqual(calls[0].args, []string{"tab", "create", "--focus"}) {
			t.Fatalf("herdr create args = %v, want [tab create --focus]", calls[0].args)
		}
	})

	t.Run("herdr_step2_failure_closes_created_tab", func(t *testing.T) {
		var calls []recordedMuxCall
		step2Err := errors.New("pane run exit status 1")
		h := &MuxHandoff{
			mux:            muxHerdr,
			exePath:        "/usr/bin/nyala",
			herdrWorkspace: "w1",
			runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
				calls = append(calls, recordedMuxCall{name: name, args: append([]string(nil), args...)})
				if len(args) >= 2 && args[0] == "tab" && args[1] == "create" {
					return []byte(`{"result":{"tab":{"tab_id":"w1:t42"},"root_pane":{"pane_id":"w1:p42"}}}`), nil
				}
				if len(args) >= 2 && args[0] == "pane" && args[1] == "run" {
					return nil, step2Err
				}
				return nil, nil
			},
		}
		err := h.OpenTarget("TARGET_FAIL")
		if !errors.Is(err, step2Err) {
			t.Fatalf("OpenTarget error = %v, want %v", err, step2Err)
		}
		if len(calls) != 3 {
			t.Fatalf("herdr calls = %d (%#v), want 3 (create, run, close)", len(calls), calls)
		}
		wantClose := recordedMuxCall{name: "herdr", args: []string{"tab", "close", "w1:t42"}}
		if !reflect.DeepEqual(calls[2], wantClose) {
			t.Fatalf("cleanup call = %#v, want %#v", calls[2], wantClose)
		}
	})

	t.Run("fallback_outside_multiplexer_or_screen", func(t *testing.T) {
		for _, kind := range []multiplexerKind{muxNone, muxScreen} {
			h := &MuxHandoff{mux: kind, exePath: "/usr/bin/nyala"}
			if h.Available() {
				t.Errorf("mux %d reported Available() = true, want false", kind)
			}
			if err := h.OpenTarget("TARGET_1"); err == nil {
				t.Errorf("mux %d OpenTarget = nil, want fallback error", kind)
			}
		}
	})

	t.Run("fallback_missing_cli_nonzero_exit_and_bad_json", func(t *testing.T) {
		cases := []struct {
			name       string
			mux        multiplexerKind
			out        []byte
			err        error
			wantClosed string
		}{
			{"missing_binary", muxTmux, nil, exec.ErrNotFound, ""},
			{"nonzero_exit", muxZellij, nil, errors.New("exit status 1"), ""},
			{"herdr_invalid_json", muxHerdr, []byte("not-json"), nil, ""},
			{"herdr_missing_pane_id", muxHerdr, []byte(`{"result":{"tab":{"tab_id":"w1:t3"},"root_pane":{}}}`), nil, "w1:t3"},
			{"herdr_malformed_root_pane_closes_tab", muxHerdr, []byte(`{"result":{"root_pane":123,"tab":{"tab_id":"w1:t4"}}}`), nil, "w1:t4"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				closedTab := ""
				h := &MuxHandoff{
					mux:     tc.mux,
					exePath: "/usr/bin/nyala",
					runCmd: func(_ context.Context, _ string, args ...string) ([]byte, error) {
						if len(args) >= 3 && args[0] == "tab" && args[1] == "close" {
							closedTab = args[2]
							return nil, nil
						}
						return tc.out, tc.err
					},
				}
				if err := h.OpenTarget("TARGET_ERR"); err == nil {
					t.Fatalf("%s: OpenTarget returned nil, want error", tc.name)
				}
				if closedTab != tc.wantClosed {
					t.Errorf("%s: closed tab = %q, want %q", tc.name, closedTab, tc.wantClosed)
				}
			})
		}
	})
}
