package viewer

import (
	"os"
	"strconv"
	"strings"
)

// configureTmuxKitty verifies the static tmux eligibility gates for Kitty
// passthrough and runs the wrapped direct probe. When the probe succeeds it
// enables tmux Kitty immediately; when an eligible pane goes unanswered (for
// example because it started unfocused) it arms tmuxKittyProbePending for one
// focus-in retry. An explicit error reply leaves tmuxKittyProbePending unset.
func configureTmuxKitty(st *State, session tmuxSession, verified bool, termID string, realGeometry bool, transportFlag string, probe func() (ok, answered bool)) bool {
	if os.Getenv("NYALA_TMUX_KITTY") != "1" || !verified || !realGeometry ||
		transportFlag == string(KittyTransportSHM) || !tmuxSixelSupported(termID) ||
		!tmuxKittyGridFits(st.Cols, engineRows(st.Rows)) {
		return false
	}
	if !tmuxKittyClientOK(session, os.Environ()) {
		return false
	}
	passthrough, err := session.query("show-options", "-Apqv", "-t", session.paneID, "allow-passthrough")
	if err != nil || strings.TrimSpace(passthrough) != "on" {
		return false
	}
	size, err := session.query("show-options", "-sv", "input-buffer-size")
	bytes, parseErr := strconv.ParseUint(strings.TrimSpace(size), 10, 64)
	// One wrapped 4096-byte Kitty continuation must fit, including framing
	// and tmux's power-of-two allocation.
	if err != nil || parseErr != nil || bytes < 8192 {
		return false
	}
	var ok, answered bool
	if probe != nil {
		ok, answered = probe()
	}
	if ok {
		st.kittyTmux = true
		st.kittyTransport = KittyTransportDirect
		return true
	}
	if !answered {
		st.tmuxKittyProbePending = true
	}
	return false
}

func tmuxKittyClientOK(session tmuxSession, environ []string) bool {
	if len(session.clients) != 1 {
		return false
	}
	client := session.clients[0]
	return client.utf8 && client.hasFeature("RGB") && client.termName != "" &&
		!tmuxClientIsNested(client.termName) && !hasOuterMultiplexer(environ)
}
