package viewer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// muxHandoffTimeout bounds bare-CLI multiplexer commands so a stalled or
// unreachable multiplexer never wedges tab creation or detach.
const muxHandoffTimeout = 5 * time.Second

// MuxHandoffConfig configures bare-CLI multiplexer tab hand-off for a Nyala
// session. ExePath is the Nyala executable to spawn (defaulting to
// os.Executable when empty) and PropagatedFlags are the CLI flags appended
// after --target <id>.
type MuxHandoffConfig struct {
	ExePath         string
	PropagatedFlags []string
}

type muxCommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultMuxCommandRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// MuxHandoff spawns new Nyala instances attached to an existing shared-profile
// CDP target in the detected host terminal multiplexer (Herdr, tmux, or Zellij)
// using bare CLI commands with no multiplexer plugins.
type MuxHandoff struct {
	mux             multiplexerKind
	exePath         string
	propagatedFlags []string
	herdrWorkspace  string
	timeout         time.Duration
	runCmd          muxCommandRunner
}

// NewMuxHandoff returns a multiplexer hand-off launcher configured for the
// detected host multiplexer and cfg. Call Available to check whether a
// supported multiplexer and executable path were resolved.
func NewMuxHandoff(cfg MuxHandoffConfig) *MuxHandoff {
	exePath := cfg.ExePath
	if exePath == "" {
		if resolved, err := os.Executable(); err == nil {
			exePath = resolved
		}
	}
	return &MuxHandoff{
		mux:             detectMultiplexer(),
		exePath:         exePath,
		propagatedFlags: slices.Clone(cfg.PropagatedFlags),
		herdrWorkspace:  os.Getenv("HERDR_WORKSPACE_ID"),
		timeout:         muxHandoffTimeout,
		runCmd:          defaultMuxCommandRunner,
	}
}

func isSupportedHandoffMux(mux multiplexerKind) bool {
	return mux == muxTmux || mux == muxZellij || mux == muxHerdr
}

// Available reports whether bare-CLI multiplexer hand-off is supported in the
// current environment.
func (h *MuxHandoff) Available() bool {
	return h != nil && isSupportedHandoffMux(h.mux) && h.exePath != ""
}

func (h *MuxHandoff) effectiveTimeout() time.Duration {
	if h != nil && h.timeout > 0 {
		return h.timeout
	}
	return muxHandoffTimeout
}

func (h *MuxHandoff) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	runner := h.runCmd
	if runner == nil {
		runner = defaultMuxCommandRunner
	}
	return runner(ctx, name, args...)
}

// OpenTarget spawns a new multiplexer tab or window running Nyala attached to
// targetID. Any error indicates hand-off failed and the caller should fall back
// to Layer 1 in-Nyala tabs.
func (h *MuxHandoff) OpenTarget(targetID string) error {
	if !h.Available() {
		return fmt.Errorf("viewer: multiplexer hand-off is unavailable")
	}
	if targetID == "" {
		return fmt.Errorf("viewer: target ID is empty")
	}

	nyalaArgs := make([]string, 0, 3+len(h.propagatedFlags))
	nyalaArgs = append(nyalaArgs, h.exePath, "--target", targetID)
	nyalaArgs = append(nyalaArgs, h.propagatedFlags...)

	ctx, cancel := context.WithTimeout(context.Background(), h.effectiveTimeout())
	defer cancel()

	switch h.mux {
	case muxTmux:
		args := make([]string, 0, 2+len(nyalaArgs))
		args = append(args, "new-window", "--")
		args = append(args, nyalaArgs...)
		if _, err := h.run(ctx, "tmux", args...); err != nil {
			return fmt.Errorf("viewer: tmux new-window: %w", err)
		}
		return nil
	case muxZellij:
		args := make([]string, 0, 4+len(nyalaArgs))
		args = append(args, "action", "new-tab", "--close-on-exit", "--")
		args = append(args, nyalaArgs...)
		if _, err := h.run(ctx, "zellij", args...); err != nil {
			return fmt.Errorf("viewer: zellij action new-tab: %w", err)
		}
		return nil
	case muxHerdr:
		return h.openTargetHerdr(ctx, nyalaArgs)
	default:
		return fmt.Errorf("viewer: multiplexer hand-off is unavailable")
	}
}

func (h *MuxHandoff) openTargetHerdr(ctx context.Context, nyalaArgs []string) error {
	for _, arg := range nyalaArgs {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return fmt.Errorf("viewer: herdr hand-off argument contains unsupported control byte")
		}
	}

	createArgs := []string{"tab", "create"}
	if h.herdrWorkspace != "" {
		createArgs = append(createArgs, "--workspace", h.herdrWorkspace)
	}
	createArgs = append(createArgs, "--focus")

	out, err := h.run(ctx, "herdr", createArgs...)
	if err != nil {
		return fmt.Errorf("viewer: herdr tab create: %w", err)
	}

	var envelope struct {
		Result struct {
			Tab      json.RawMessage `json:"tab"`
			RootPane json.RawMessage `json:"root_pane"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		return fmt.Errorf("viewer: decode herdr tab create JSON: %w", err)
	}

	var tab struct {
		TabID string `json:"tab_id"`
	}
	if len(envelope.Result.Tab) > 0 {
		if err := json.Unmarshal(envelope.Result.Tab, &tab); err != nil {
			return fmt.Errorf("viewer: decode herdr tab create JSON: %w", err)
		}
	}
	tabID := strings.TrimSpace(tab.TabID)

	cleanup := true
	defer func() {
		if cleanup && tabID != "" {
			h.closeHerdrTab(tabID)
		}
	}()

	var rootPane struct {
		PaneID string `json:"pane_id"`
	}
	if len(envelope.Result.RootPane) > 0 {
		if err := json.Unmarshal(envelope.Result.RootPane, &rootPane); err != nil {
			return fmt.Errorf("viewer: decode herdr tab create JSON: %w", err)
		}
	}
	paneID := strings.TrimSpace(rootPane.PaneID)
	if paneID == "" {
		return fmt.Errorf("viewer: herdr tab create response missing root pane ID")
	}

	cmdLine := "exec " + posixQuoteArgs(nyalaArgs)
	if _, err := h.run(ctx, "herdr", "pane", "run", paneID, cmdLine); err != nil {
		return fmt.Errorf("viewer: herdr pane run: %w", err)
	}
	cleanup = false
	return nil
}

func (h *MuxHandoff) closeHerdrTab(tabID string) {
	ctx, cancel := context.WithTimeout(context.Background(), h.effectiveTimeout())
	defer cancel()
	_, _ = h.run(ctx, "herdr", "tab", "close", tabID)
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func posixQuoteArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = posixSingleQuote(arg)
	}
	return strings.Join(quoted, " ")
}
