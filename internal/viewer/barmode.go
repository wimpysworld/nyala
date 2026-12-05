package viewer

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
)

// barMode selects what the bottom bar row shows and how it dispatches input.
// The zero value is chrome, the normal button-and-URL row; edit swaps the row
// for the URL editor, menu for the command list, about for the version line,
// and find for the page-search field. Every mode is exactly one row and
// repaints through the same bar fold in assemble.
type barMode int

const (
	// barModeChrome is the normal bar: buttons, indicator, URL, menu.
	barModeChrome barMode = iota
	// barModeEdit is the inline URL editor (URL click or Ctrl+L).
	barModeEdit
	// barModeMenu is the in-bar command menu (☰ click or Alt+F).
	barModeMenu
	// barModeAbout is the in-bar version line (About in the menu).
	barModeAbout
	// barModeFind is the in-bar page-search field (Ctrl+F).
	barModeFind
)

// barCommand is one entry in the bar's command registry: the menu renders the
// names and Enter or a click runs the action. run reports whether the command
// ends the session, riding the same quit path as Ctrl+Q. The future command
// palette reuses this registry.
type barCommand struct {
	name string
	run  func(s *streamSession) (quit bool)
}

// FPS command labels. The label names the action activating the item performs,
// not the current state, so the user reads what will happen rather than
// inferring it. Both are the same width, so the menu row and its click spans
// keep their columns across a toggle.
const (
	barCommandShowFPS = "Show FPS"
	barCommandHideFPS = "Hide FPS"
)

// barCommands returns the command registry backing the menu: the fps item
// shows or hides the bar's live fps segment, Copy writes the page's selection to
// the terminal clipboard, optional tab commands open, cycle, detach, and close
// tabs when the engine supports tab control, About swaps the bar to the version
// line, and Quit ends the session through the existing teardown path. Detach Tab
// appears only when multiple tabs are open and multiplexer hand-off is
// available. fpsShown is the current segment state, which picks the fps item's
// label.
//
// Copy is here as well as on Alt+W because the chord is the one page action a
// reader cannot discover from the row. Opening the menu never touches the page,
// so the selection the command copies is still there when it runs.
func barCommands(fpsShown, hasTabs bool, tabCount int, canDetach bool) []barCommand {
	fps := barCommandShowFPS
	if fpsShown {
		fps = barCommandHideFPS
	}
	cmds := []barCommand{
		{name: fps, run: func(s *streamSession) bool { s.toggleFPS(); return false }},
		{name: "Copy", run: func(s *streamSession) bool { s.copySelection(); s.leaveMode(); return false }},
	}
	if hasTabs {
		cmds = append(cmds, barCommand{
			name: "New Tab",
			run:  func(s *streamSession) bool { s.leaveMode(); s.newTab(); return false },
		})
		if tabCount > 1 {
			cmds = append(cmds, barCommand{
				name: "Next Tab",
				run:  func(s *streamSession) bool { s.leaveMode(); s.switchTab(1); return false },
			})
			if canDetach {
				cmds = append(cmds, barCommand{
					name: "Detach Tab",
					run:  func(s *streamSession) bool { s.leaveMode(); s.detachTab(); return false },
				})
			}
			cmds = append(cmds, barCommand{
				name: "Close Tab",
				run: func(s *streamSession) bool {
					if s.closeTab() {
						return true
					}
					s.leaveMode()
					return false
				},
			})
		}
	}
	cmds = append(cmds,
		barCommand{name: "About", run: func(s *streamSession) bool { s.enterAbout(); return false }},
		barCommand{name: "Quit", run: func(*streamSession) bool { return true }},
	)
	return cmds
}

// barCommandNames returns the registry names in menu order.
func barCommandNames(fpsShown, hasTabs bool, tabCount int, canDetach bool) []string {
	cmds := barCommands(fpsShown, hasTabs, tabCount, canDetach)
	names := make([]string, len(cmds))
	for i, c := range cmds {
		names[i] = c.name
	}
	return names
}

// barSpanClose is the barSpan item id of the ✕ close button in the menu and
// About rows.
const barSpanClose = -1

// barSpan is one clickable region of a menu or About row: the item index it
// activates (or barSpanClose), its 1-based start column, and its width in
// cells.
type barSpan struct {
	item  int
	col   int
	width int
}

// spanAt returns the item id of the span at the 1-based column and whether
// one is there.
func spanAt(spans []barSpan, col int) (int, bool) {
	for _, s := range spans {
		if col >= s.col && col < s.col+s.width {
			return s.item, true
		}
	}
	return 0, false
}

// closeAnchoredRow pads a left-built row to cols and anchors the ✕ close
// button to the right corner, mirroring the chrome ☰ anchor. It returns the
// row, exactly cols cells wide with no escapes, and the spans extended with
// the close span. A row too narrow for the close button is truncated with the
// ellipsis and keeps only the spans that fit whole.
func closeAnchoredRow(cols int, left string, spans []barSpan) (string, []barSpan) {
	if cols <= 0 {
		return "", nil
	}
	leftW := runewidth.StringWidth(left)
	closeText := " " + barGlyphClose + " "
	closeW := runewidth.StringWidth(closeText)
	pad := cols - leftW - closeW
	if pad < 0 {
		content := runewidth.FillRight(runewidth.Truncate(left, cols, barEllipsis), cols)
		var kept []barSpan
		for _, s := range spans {
			if s.col+s.width-1 <= cols {
				kept = append(kept, s)
			}
		}
		return content, kept
	}
	content := left + strings.Repeat(" ", pad) + closeText
	spans = append(spans, barSpan{item: barSpanClose, col: cols - closeW + 1, width: closeW})
	return content, spans
}

// menuWindow picks the inclusive [start, end] item range to display in a menu
// row of avail cells before the close button, together with whether left and
// right overflow markers are shown. All items are returned when they fit.
// Otherwise the window always includes sel: anchored at the start when a prefix
// reaches sel, anchored at the end when a suffix reaches sel, or around sel
// with both overflow markers when neither end reaches it. When even sel and its
// markers exceed avail, it returns [sel, sel] without markers so the caller can
// let closeAnchoredRow fit or truncate it.
func menuWindow(widths []int, sepW, leftW, rightW, avail, sel int) (start, end int, leftMark, rightMark bool) {
	n := len(widths)
	total := (n - 1) * sepW
	for _, w := range widths {
		total += w
	}
	if total <= avail {
		return 0, n - 1, false, false
	}

	prefixEnd := -1
	for w, i := 0, 0; i < n-1; i++ {
		if i > 0 {
			w += sepW
		}
		w += widths[i]
		if w+rightW > avail {
			break
		}
		prefixEnd = i
	}
	if prefixEnd >= sel {
		return 0, prefixEnd, false, true
	}

	suffixStart := n
	for w, i := 0, n-1; i > 0; i-- {
		if i < n-1 {
			w += sepW
		}
		w += widths[i]
		if leftW+w > avail {
			break
		}
		suffixStart = i
	}
	if suffixStart <= sel {
		return suffixStart, n - 1, true, false
	}

	if sel > 0 && sel < n-1 && leftW+widths[sel]+rightW <= avail {
		start, end = sel, sel
		w := leftW + widths[sel] + rightW
		for end+1 < n-1 && w+sepW+widths[end+1] <= avail {
			end++
			w += sepW + widths[end]
		}
		for start-1 > 0 && w+sepW+widths[start-1] <= avail {
			start--
			w += sepW + widths[start]
		}
		return start, end, true, true
	}

	return sel, sel, false, false
}

// renderBarMenu lays out the in-bar menu row `Show FPS │ About │ Quit │ ✕` for
// a cols-wide terminal: each command name is a padded click target, and the
// close button anchors to the right corner. When the full list does not fit
// beside the close button, the row windows around sel with ellipsis overflow
// markers so the highlighted command stays visible and clickable. It returns
// the plain row content and the click spans; the caller bolds the highlighted
// item with boldSpan.
func renderBarMenu(cols int, names []string, sel int) (string, []barSpan) {
	if cols <= 0 || len(names) == 0 {
		return closeAnchoredRow(cols, "", nil)
	}
	if sel < 0 {
		sel = 0
	} else if sel >= len(names) {
		sel = len(names) - 1
	}

	sepW := runewidth.StringWidth(barSeparator)
	closeW := runewidth.StringWidth(" " + barGlyphClose + " ")
	leftOverflow := " " + barEllipsis + " " + barSeparator
	rightOverflow := barSeparator + " " + barEllipsis + " "
	leftOverflowW := runewidth.StringWidth(leftOverflow)
	rightOverflowW := runewidth.StringWidth(rightOverflow)

	widths := make([]int, len(names))
	for i, n := range names {
		widths[i] = runewidth.StringWidth(" " + n + " ")
	}
	start, end, leftMark, rightMark := menuWindow(widths, sepW, leftOverflowW, rightOverflowW, cols-closeW, sel)

	var left strings.Builder
	spans := make([]barSpan, 0, end-start+2)
	col := 1
	if leftMark {
		left.WriteString(leftOverflow)
		col += leftOverflowW
	}
	for i := start; i <= end; i++ {
		if i > start {
			left.WriteString(barSeparator)
			col += sepW
		}
		text := " " + names[i] + " "
		w := widths[i]
		spans = append(spans, barSpan{item: i, col: col, width: w})
		left.WriteString(text)
		col += w
	}
	if rightMark {
		left.WriteString(rightOverflow)
	}
	return closeAnchoredRow(cols, left.String(), spans)
}

// renderBarEdit lays out the URL editor row: the ❯ prompt, then the editor's
// viewport-windowed text padded to the row end.
func renderBarEdit(cols int, e *urlEditor) (content string, cursorCol, promptW int) {
	return fieldRow(cols, barGlyphPrompt+" ", e)
}

// fieldRow lays out one bar text field: the prompt, then the editor's
// viewport-windowed text padded to the width. It returns the plain row content,
// exactly width cells wide, the terminal cursor's 1-based column at the edit
// position, and the cells the prompt took. A width too narrow for the prompt
// gives every cell to the text, reporting a zero prompt width. The caller keeps
// that width so a click maps against the row as drawn rather than a recomputed
// layout that could disagree about the narrow case. The URL editor and the find
// field share it, so both rows measure and place their caret the same way.
func fieldRow(width int, prompt string, e *urlEditor) (content string, cursorCol, promptW int) {
	if width <= 0 {
		return "", 1, 0
	}
	pw := runewidth.StringWidth(prompt)
	if width-pw < 1 {
		prompt, pw = "", 0
	}
	visible, cursorCell := e.view(width - pw)
	return prompt + runewidth.FillRight(visible, width-pw), pw + cursorCell + 1, pw
}

// Terminal controls for paste and the cursor. Bracketed paste (mode 2004) is
// on for the whole session, enabled beside the full-screen escapes and
// disabled by exitTerminal on every teardown, so every paste arrives as one
// unit whether it lands in the page or the URL editor. The cursor, hidden
// globally by enterFullScreen, shows only while the editor parks it at the
// edit position.
const (
	enableBracketedPaste  = "\x1b[?2004h"
	disableBracketedPaste = "\x1b[?2004l"
	showCursor            = "\x1b[?25h"
	hideCursor            = "\x1b[?25l"
)

// currentURL returns the engine's last committed URL, falling back to the
// launch URL before the first commit, the string the bar and the editor
// prefill show. The page controls that URL, so control characters are
// stripped here at the display boundary: the bar writes it inside an SGR run,
// and a smuggled C0 or C1 byte would otherwise reach the terminal as an
// escape.
func (s *streamSession) currentURL() string {
	url := s.launchURL
	if s.eng != nil {
		if current := s.eng.CurrentURL(); current != "" {
			url = current
		}
	}
	return stripControls(url)
}

// stripControls removes C0 controls, DEL, and C1 controls from s, returning s
// unchanged (no allocation) when it is already clean.
func stripControls(s string) string {
	if !strings.ContainsFunc(s, isControlRune) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !isControlRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// repaintBar repaints the bar row through the ordered control path; a
// one-row terminal has no bar and repaints nothing.
func (s *streamSession) repaintBar() {
	if b := s.barBytes(); b != nil {
		_ = s.emitControl(b)
	}
}

// enterEdit swaps the bar to URL edit mode: the editor prefills the current
// URL with the cursor at the end and the terminal cursor shows so the repaint
// can park it at the edit position. Bracketed paste is already on for the
// session, so the mode leaves it alone. A one-row terminal has no bar row to
// draw the editor on, so entering would swallow keys in an invisible modal; the
// request is ignored instead.
func (s *streamSession) enterEdit() {
	if s.st.Rows < 2 {
		return
	}
	s.barMode = barModeEdit
	s.pressedSet = false
	s.editor = newURLEditor(s.currentURL())
	var buf bytes.Buffer
	buf.WriteString(showCursor)
	s.appendBar(&buf)
	_ = s.emitControl(buf.Bytes())
}

// leaveEdit restores chrome mode from the editor: the terminal cursor hides
// again. Bracketed paste stays on, so the next paste reaches the page as one
// unit.
func (s *streamSession) leaveEdit() {
	s.barMode = barModeChrome
	s.editor = nil
	var buf bytes.Buffer
	buf.WriteString(hideCursor)
	s.appendBar(&buf)
	_ = s.emitControl(buf.Bytes())
}

// commitEdit applies the schemeless rule to the edited text and navigates. A
// refused line (no scheme and no dot, or empty) keeps the editor open.
func (s *streamSession) commitEdit() {
	url, ok := commitURL(s.editor.String())
	if !ok {
		return
	}
	s.openURL(url)
	s.leaveEdit()
}

// openURL forwards one typed URL to the engine through the same serialised
// worker as keys, so a commit never overtakes an earlier queued key.
func (s *streamSession) openURL(url string) {
	if s.keySender != nil {
		s.keySender.sendOpen(url)
		return
	}
	s.eng.OpenURL(url)
}

// enterMenu swaps the bar to menu mode with the first command highlighted. A
// one-row terminal has no bar row to draw the menu on, so entering would
// swallow keys in an invisible modal; the request is ignored instead.
func (s *streamSession) enterMenu() {
	if s.st.Rows < 2 {
		return
	}
	s.barMode = barModeMenu
	s.pressedSet = false
	s.menuSel = 0
	s.repaintBar()
}

// enterAbout swaps the bar to the About line.
func (s *streamSession) enterAbout() {
	s.barMode = barModeAbout
	s.repaintBar()
}

// leaveMode restores chrome mode from the menu or About line.
func (s *streamSession) leaveMode() {
	s.barMode = barModeChrome
	s.repaintBar()
}

// closeBarModeForAction closes the active temporary bar mode before a global
// action needs the chrome row. Closing find also clears its page highlights.
func (s *streamSession) closeBarModeForAction() {
	switch s.barMode {
	case barModeEdit:
		s.leaveEdit()
	case barModeFind:
		s.leaveFind()
	case barModeMenu, barModeAbout:
		s.leaveMode()
	}
}

// exitBarModeIfHidden restores chrome mode when a resize left the terminal
// with no bar row: a mode that cannot draw must not keep swallowing keys as
// an invisible modal. Leaving edit or find mode also hides the cursor again,
// and leaving find clears the search like any other close.
func (s *streamSession) exitBarModeIfHidden() {
	if s.st.Rows >= 2 || s.barMode == barModeChrome {
		return
	}
	switch s.barMode {
	case barModeEdit:
		s.leaveEdit()
	case barModeFind:
		s.leaveFind()
	default:
		s.leaveMode()
	}
}

// activateMenu runs the registry command at index i and reports whether it
// quits the session.
func (s *streamSession) activateMenu(i int) bool {
	hasTabs, tabCount, canDetach := s.tabMenuState()
	cmds := barCommands(s.fpsBadgeShown(), hasTabs, tabCount, canDetach)
	if i < 0 || i >= len(cmds) {
		return false
	}
	return cmds[i].run(s)
}

// editorKey applies one key to a bar text field and reports whether the field
// consumed it: printable bytes and assembled runes insert, a paste inserts as
// one unit, Left, Right, Home, and End move the caret, and the readline subset
// (Ctrl+A, Ctrl+E, Ctrl+K, Ctrl+U, Ctrl+W, Delete, Backspace) edits. It
// consumes nothing else, so the keys a mode binds for itself, Enter, Esc, the
// quit keys, the Alt chords, and the remaining page keys, come back to the
// caller. The URL editor and the find field share it, so one text-editing path
// serves both and they differ only in those bindings.
func editorKey(e *urlEditor, ev keyEvent) bool {
	switch {
	case ev.paste != "":
		e.insertText(ev.paste)
	case ev.r != 0:
		e.insertRune(ev.r)
	case ev.scroll != ScrollNone:
		switch ev.scroll {
		case ScrollLeft:
			e.moveLeft()
		case ScrollRight:
			e.moveRight()
		case ScrollHome:
			e.moveHome()
		case ScrollEnd:
			e.moveEnd()
		default:
			return false
		}
	case ev.act != actionNone:
		if ev.act != actionDelete {
			return false
		}
		e.deleteForward()
	default:
		switch ev.b {
		case keyCtrlA:
			e.moveHome()
		case keyCtrlE:
			e.moveEnd()
		case keyCtrlK:
			e.killToEnd()
		case keyCtrlU:
			e.clearAll()
		case keyCtrlW:
			e.deleteWord()
		case keyDel, keyBackspace:
			e.backspace()
		default:
			if !printableByte(ev.b) {
				return false
			}
			e.insertRune(rune(ev.b))
		}
	}
	return true
}

// handleEditKey routes one non-global key to the URL editor. While editing, every key
// belongs to the editor: the shared field path takes the text and edit keys,
// Enter commits through the schemeless rule, and Esc cancels. Unbound Alt chords
// and page keys are swallowed so nothing reaches CDP; only the quit keys keep their
// meaning, so a wedged session can never trap the user.
func (s *streamSession) handleEditKey(ev keyEvent) (quit bool) {
	if !editorKey(s.editor, ev) {
		switch ev.b {
		case keyQuitCtrlQ, keyQuitCtrlC:
			return true
		case keyEnter:
			s.commitEdit()
			return false
		case keyEsc:
			s.leaveEdit()
			return false
		}
	}
	s.repaintBar()
	return false
}

// handleMenuKey routes one key in menu mode: Left/Right or Tab move the
// highlight with wrap, Enter activates the highlighted command, and Esc
// closes back to chrome. Everything else except the quit keys is swallowed.
func (s *streamSession) handleMenuKey(ev keyEvent) (quit bool) {
	hasTabs, tabCount, canDetach := s.tabMenuState()
	n := len(barCommands(s.fpsBadgeShown(), hasTabs, tabCount, canDetach))
	switch {
	case ev.scroll == ScrollLeft:
		s.menuSel = (s.menuSel + n - 1) % n
	case ev.scroll == ScrollRight:
		s.menuSel = (s.menuSel + 1) % n
	case ev.scroll != ScrollNone || ev.act != actionNone || ev.r != 0 || ev.paste != "":
		return false
	case ev.b == keyTab:
		s.menuSel = (s.menuSel + 1) % n
	case ev.b == keyEnter:
		return s.activateMenu(s.menuSel)
	case ev.b == keyEsc:
		s.leaveMode()
		return false
	case ev.b == keyQuitCtrlQ || ev.b == keyQuitCtrlC:
		return true
	default:
		return false
	}
	s.repaintBar()
	return false
}

// handleAboutKey routes one non-global key in About mode. Esc closes back to
// chrome, and every other key except the quit keys is swallowed.
func (s *streamSession) handleAboutKey(ev keyEvent) (quit bool) {
	if ev.scroll != ScrollNone || ev.act != actionNone || ev.r != 0 || ev.paste != "" {
		return false
	}
	switch ev.b {
	case keyEsc:
		s.leaveMode()
	case keyQuitCtrlQ, keyQuitCtrlC:
		return true
	}
	return false
}

// onBarRow reports whether a 0-based mouse row lands on the bar row: the
// bottom terminal row, present only when the terminal is at least two rows
// tall.
func (s *streamSession) onBarRow(row int) bool {
	return s.st.Rows >= 2 && row == s.st.Rows-1
}

// handleBarMouse dispatches one chrome-mode bar-row press against the spans of
// the last repaint: the nav buttons reuse the SendNav actions, the indicator
// cycles the backend like Alt+R (or like Alt+Shift+R on a right press), the
// colour badge cycles colour like Alt+C (or like Alt+Shift+C on a right press),
// the tab badge cycles tabs forwards (or backwards on a right press), the URL
// region opens the editor, and ☰ opens the menu. A press on a button holds it
// bold until the release, which handleMouse clears wherever it lands. Motion
// and wheel events on the bar are dropped: the bar row sits outside the engine
// grid and holds no draggable control.
//
// The indicator, colour badge, and tab badge read the button for their reverse
// actions. Every other segment activates on any button, because no other bar
// control has a secondary action to reveal. Nothing on the bar row reaches CDP
// either way, so a right press here raises no page context-menu event, unlike a
// right press on the page.
func (s *streamSession) handleBarMouse(ev MouseEvent) {
	if ev.Action != MouseActionPress {
		return
	}
	kind, ok := s.barLay.hit(ev.Col + 1)
	if !ok {
		return
	}
	switch kind {
	case barSegmentBack:
		s.pressSegment(kind)
		s.forwardNav(NavBack)
	case barSegmentForward:
		s.pressSegment(kind)
		s.forwardNav(NavForward)
	case barSegmentReload:
		s.pressSegment(kind)
		s.forwardNav(NavReload)
	case barSegmentHome:
		s.pressSegment(kind)
		s.forwardNav(NavHome)
	case barSegmentIndicator:
		s.pressSegment(kind)
		// The right button mirrors Alt+Shift+R: the same enabled cycle stepped
		// backwards. Every other button steps forwards like Alt+R.
		s.cycleBackend(ev.Button == MouseButtonRight)
	case barSegmentColour:
		s.pressSegment(kind)
		// The right button mirrors Alt+Shift+C. Every other button steps
		// forwards like Alt+C.
		s.cycleColour(ev.Button == MouseButtonRight)
	case barSegmentTabs:
		s.pressSegment(kind)
		// A right press cycles to the previous tab; every other press cycles forward.
		if ev.Button == MouseButtonRight {
			s.switchTab(-1)
		} else {
			s.switchTab(1)
		}
	case barSegmentURL:
		s.enterEdit()
	case barSegmentMenu:
		s.enterMenu()
	}
}

// pressSegment records the pressed bar button and repaints it bold; the
// matching release clears it.
func (s *streamSession) pressSegment(kind barSegmentKind) {
	s.pressed, s.pressedSet = kind, true
	s.repaintBar()
}

// appendBarMode renders the active non-chrome bar row into buf: the URL editor
// or the find field with the terminal cursor parked at the edit position, or the
// menu or About line with the highlight bolded. The row shares the chrome bar's
// bottom-row framing through barStyle, and the text-mode cursor park is the last
// write so it lands inside the DEC 2026 bracket after every assembled frame.
func (s *streamSession) appendBarMode(buf *bytes.Buffer) {
	row := s.st.Rows
	switch s.barMode {
	case barModeEdit:
		content, cursorCol, promptW := renderBarEdit(s.st.Cols, s.editor)
		s.editPromptW, s.editFieldW = promptW, s.st.Cols-promptW
		fmt.Fprintf(buf, "\x1b[%d;1H%s%s\x1b[0m\x1b[%d;%dH", row, s.st.barStyle(), content, row, cursorCol)
	case barModeFind:
		content, cursorCol, field, spans := renderBarFind(s.st.Cols, s.editor, renderFindCount(s.findState()))
		s.editPromptW, s.editFieldW, s.modeSpans = field.col-1, field.width, spans
		fmt.Fprintf(buf, "\x1b[%d;1H%s%s\x1b[0m\x1b[%d;%dH", row, s.st.barStyle(), content, row, cursorCol)
	case barModeMenu:
		hasTabs, tabCount, canDetach := s.tabMenuState()
		content, spans := renderBarMenu(s.st.Cols, barCommandNames(s.fpsBadgeShown(), hasTabs, tabCount, canDetach), s.menuSel)
		s.modeSpans = spans
		if sp, ok := menuSpan(spans, s.menuSel); ok {
			content = boldSpan(content, sp.col, sp.width)
		}
		fmt.Fprintf(buf, "\x1b[%d;1H%s%s\x1b[0m", row, s.st.barStyle(), content)
	case barModeAbout:
		content, spans, glyphs := renderBarAbout(s.st.Cols, aboutFields(s.aboutSnapshot()))
		s.modeSpans = spans
		// The state glyphs carry their meaning alone, so the greyscale ladder
		// writes no colour and every other mode adds the hint after layout.
		if s.st.Colour != ColourXTermGrey {
			content = colourGlyphs(content, glyphs, "\x1b[0m"+s.st.barStyle())
		}
		fmt.Fprintf(buf, "\x1b[%d;1H%s%s\x1b[0m", row, s.st.barStyle(), content)
	}
}

// menuSpan returns the span for menu item i and whether the layout holds it.
func menuSpan(spans []barSpan, i int) (barSpan, bool) {
	for _, s := range spans {
		if s.item == i {
			return s, true
		}
	}
	return barSpan{}, false
}
