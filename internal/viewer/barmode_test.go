package viewer

import (
	"bytes"
	"image"
	"io"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/wimpysworld/nyala/internal/render"
	"github.com/wimpysworld/nyala/internal/render/block"
)

// TestRenderBarMenuLayout pins the menu row: the command names in order as
// padded click targets, the ✕ close anchored to the right corner, the row
// exactly cols cells wide, and spanAt resolving clicks to items.
func TestRenderBarMenuLayout(t *testing.T) {
	const cols = 40
	content, spans := renderBarMenu(cols, []string{"About", "Quit"}, 0)
	if w := runewidth.StringWidth(content); w != cols {
		t.Fatalf("menu row width = %d, want %d", w, cols)
	}
	for _, want := range []string{"About", "Quit", barGlyphClose, barSeparator} {
		if !strings.Contains(content, want) {
			t.Fatalf("menu row %q missing %q", content, want)
		}
	}
	if len(spans) != 3 {
		t.Fatalf("menu spans = %d, want two items and the close", len(spans))
	}
	if spans[0].item != 0 || spans[1].item != 1 || spans[2].item != barSpanClose {
		t.Fatalf("menu span ids = %+v, want 0, 1, close", spans)
	}
	if end := spans[2].col + spans[2].width - 1; end != cols {
		t.Fatalf("close ends at %d, want the corner column %d", end, cols)
	}

	if item, ok := spanAt(spans, spans[1].col); !ok || item != 1 {
		t.Fatalf("spanAt(Quit col) = (%d, %v), want (1, true)", item, ok)
	}
	if _, ok := spanAt(spans, spans[0].col+spans[0].width); ok {
		t.Fatal("spanAt hit the separator cell between items")
	}
}

// TestRenderBarEdit pins the editor row: the ❯ prompt leads, the text
// follows inside the viewport window, the row is exactly cols cells wide,
// the returned cursor column tracks the edit position after the prompt, and the
// reported prompt width is the cells the prompt actually took, which a click
// maps against.
func TestRenderBarEdit(t *testing.T) {
	const cols = 20
	e := newURLEditor("a.io")
	content, cursor, promptW := renderBarEdit(cols, e)
	if w := runewidth.StringWidth(content); w != cols {
		t.Fatalf("edit row width = %d, want %d", w, cols)
	}
	if !strings.HasPrefix(content, barGlyphPrompt+" a.io") {
		t.Fatalf("edit row = %q, want the prompt then the text", content)
	}
	wantPrompt := runewidth.StringWidth(barGlyphPrompt + " ")
	if promptW != wantPrompt {
		t.Fatalf("prompt width = %d, want %d", promptW, wantPrompt)
	}
	if want := wantPrompt + 4 + 1; cursor != want {
		t.Fatalf("cursor column = %d, want %d", cursor, want)
	}

	// A row too narrow for the prompt gives every cell to the text and reports a
	// zero prompt width, so a click is not offset past a prompt that never drew.
	narrow, _, narrowPrompt := renderBarEdit(1, newURLEditor("a"))
	if narrowPrompt != 0 {
		t.Fatalf("narrow-row prompt width = %d, want 0", narrowPrompt)
	}
	if runewidth.StringWidth(narrow) != 1 {
		t.Fatalf("narrow edit row = %q, want one cell", narrow)
	}
}

// TestBoldSpan pins the press-feedback styling: the span's cells gain SGR
// bold with a matching reset, an out-of-row span leaves the content
// untouched, and a span running to the row end still closes its bold.
func TestBoldSpan(t *testing.T) {
	if got := boldSpan("abcdef", 2, 3); got != "a\x1b[1mbcd\x1b[22mef" {
		t.Fatalf("boldSpan mid = %q", got)
	}
	if got := boldSpan("abc", 1, 3); got != "\x1b[1mabc\x1b[22m" {
		t.Fatalf("boldSpan whole = %q", got)
	}
	if got := boldSpan("abc", 9, 3); got != "abc" {
		t.Fatalf("boldSpan outside = %q, want unchanged", got)
	}
}

// TestBarLayoutHit pins the chrome hit-test: each button span resolves to its
// kind, the URL region resolves anywhere inside it, and a separator cell
// resolves to nothing.
func TestBarLayoutHit(t *testing.T) {
	_, l := renderBar(80, barContent{indicator: "⬒", colour: "240a", url: "https://example.org/"})
	for _, kind := range []barSegmentKind{
		barSegmentBack, barSegmentForward, barSegmentReload, barSegmentHome,
		barSegmentURL, barSegmentIndicator, barSegmentColour, barSegmentMenu,
	} {
		seg, ok := l.segment(kind)
		if !ok {
			t.Fatalf("segment %d missing", kind)
		}
		for _, col := range []int{seg.col, seg.col + seg.width - 1} {
			if got, ok := l.hit(col); !ok || got != kind {
				t.Fatalf("hit(%d) = (%d, %v), want (%d, true)", col, got, ok, kind)
			}
		}
	}
	back, _ := l.segment(barSegmentBack)
	if _, ok := l.hit(back.col + back.width); ok {
		t.Fatal("hit resolved the separator cell after the back button")
	}
	indicator, _ := l.segment(barSegmentIndicator)
	colour, _ := l.segment(barSegmentColour)
	menu, _ := l.segment(barSegmentMenu)
	for _, col := range []int{indicator.col + indicator.width, colour.col + colour.width} {
		if _, ok := l.hit(col); ok {
			t.Fatalf("hit resolved a status separator at column %d", col)
		}
	}
	if colour.col+colour.width >= menu.col {
		t.Fatalf("colour badge ends at %d, menu starts at %d", colour.col+colour.width-1, menu.col)
	}
}

// modeSession builds a synchronous-dispatch session for the bar-mode tests:
// no keySender, so engine calls run inline, and the tty is a plain buffer.
func modeSession(t *testing.T, eng streamTestEngine) (*streamSession, *State) {
	t.Helper()
	st := NewState(80, 24)
	s := dispatchSession(eng, &st)
	s.version = "dev"
	return s, &st
}

// TestEditModeLifecycle pins the URL editor lifecycle: Ctrl+L enters edit
// mode prefilled with the current URL and enables bracketed paste and the
// cursor, text and edit keys route to the editor, Enter applies the schemeless
// rule and navigates, and a refused commit keeps the editor open.
func TestEditModeLifecycle(t *testing.T) {
	var opened []string
	var sent []string
	var captureBackends []string
	s, _ := modeSession(t, streamTestEngine{
		currentURL:         "https://example.org/",
		openURL:            func(u string) { opened = append(opened, u) },
		sendKey:            func(code string) { sent = append(sent, code) },
		onConfigureCapture: func(name string) { captureBackends = append(captureBackends, name) },
	})

	if quit := s.handleKey(keyEvent{b: keyCtrlL}); quit {
		t.Fatal("Ctrl+L quit")
	}
	if s.barMode != barModeEdit || s.editor == nil {
		t.Fatalf("Ctrl+L did not enter edit mode: mode %d", s.barMode)
	}
	if s.editor.String() != "https://example.org/" {
		t.Fatalf("editor prefill = %q, want the current URL", s.editor.String())
	}
	out := s.tty.(interface{ String() string }).String()
	if !strings.Contains(out, showCursor) {
		t.Fatalf("edit entry escapes missing from %q", out)
	}
	// Bracketed paste belongs to the session, not the mode: entering must not
	// re-enable it, so leaving cannot turn the page's paste route off.
	if strings.Contains(out, enableBracketedPaste) {
		t.Fatalf("edit entry toggled the session paste mode: %q", out)
	}

	// A page scroll key still belongs to the editor and forwards nothing.
	s.handleKey(keyEvent{scroll: ScrollUp})
	if len(captureBackends) != 0 || len(sent) != 0 {
		t.Fatalf("edit mode leaked input: ConfigureCapture calls %v, keys %v", captureBackends, sent)
	}

	// Retype a schemeless host and commit: the rule prepends https://.
	s.handleKey(keyEvent{b: keyCtrlU})
	for _, b := range []byte("a.io/x") {
		s.handleKey(keyEvent{b: b})
	}
	if quit := s.handleKey(keyEvent{b: keyEnter}); quit {
		t.Fatal("commit quit")
	}
	if len(opened) != 1 || opened[0] != "https://a.io/x" {
		t.Fatalf("OpenURL calls = %v, want [https://a.io/x]", opened)
	}
	if s.barMode != barModeChrome || s.editor != nil {
		t.Fatalf("commit did not return to chrome: mode %d", s.barMode)
	}
}

// TestPaletteToggleKeepsBarModeOwnership checks that Alt+P changes the palette
// policy while Edit, menu, and find keep ownership of the bar.
func TestPaletteToggleKeepsBarModeOwnership(t *testing.T) {
	for _, tc := range []struct {
		name  string
		enter func(*streamSession)
		mode  barMode
	}{
		{"Edit", func(s *streamSession) { s.enterEdit() }, barModeEdit},
		{"menu", func(s *streamSession) { s.enterMenu() }, barModeMenu},
		{"find", func(s *streamSession) { s.enterFind() }, barModeFind},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := streamTestEngine{currentURL: "https://example.org/"}
			s, st := modeSession(t, eng)
			s.ctl = &control{pending: make(chan captureConfig, 1)}
			st.Backend = BackendBlock
			st.Colour = ColourXTerm256
			st.paletteQueryOK = true
			tc.enter(s)
			if s.barMode != tc.mode {
				t.Fatalf("mode after entry = %d, want %d", s.barMode, tc.mode)
			}
			out := s.tty.(*bytes.Buffer)
			out.Reset()

			s.handleKey(keyEvent{act: actionTogglePalette})

			if !st.staticPaletteSelected || s.barMode != tc.mode || !strings.Contains(out.String(), clearScreen) {
				t.Fatalf("Alt+P did not update %s in place: static %t, mode %d, output %q",
					tc.name, st.staticPaletteSelected, s.barMode, out.String())
			}
		})
	}
}

// TestEditModeRefusesDotlessCommit pins the schemeless refusal: a dotless
// line does not navigate and the editor stays open; Esc then cancels without
// navigating and restores the cursor and paste modes.
func TestEditModeRefusesDotlessCommit(t *testing.T) {
	var opened []string
	s, _ := modeSession(t, streamTestEngine{
		openURL: func(u string) { opened = append(opened, u) },
	})
	s.handleKey(keyEvent{b: keyCtrlL})
	s.handleKey(keyEvent{b: keyCtrlU})
	for _, b := range []byte("nodots") {
		s.handleKey(keyEvent{b: b})
	}
	s.handleKey(keyEvent{b: keyEnter})
	if len(opened) != 0 || s.barMode != barModeEdit {
		t.Fatalf("dotless commit navigated (%v) or left edit mode (%d)", opened, s.barMode)
	}

	s.handleKey(keyEvent{b: keyEsc})
	if s.barMode != barModeChrome || len(opened) != 0 {
		t.Fatalf("Esc did not cancel cleanly: mode %d, opened %v", s.barMode, opened)
	}
	out := s.tty.(interface{ String() string }).String()
	if !strings.Contains(out, hideCursor) {
		t.Fatalf("edit exit escapes missing from %q", out)
	}
	if strings.Contains(out, disableBracketedPaste) {
		t.Fatalf("edit exit turned the session paste mode off: %q", out)
	}
}

// TestEditModeClickPlacesCursor pins the click routing in edit mode: a bar-row
// press places the caret at the clicked cell against the prompt width the last
// repaint measured, the editor stays open, and no mouse event reaches the page.
// The prompt cells and the cell after the text are pinned too, so the whole row
// is predictable.
func TestEditModeClickPlacesCursor(t *testing.T) {
	barRow := 23
	promptW := runewidth.StringWidth(barGlyphPrompt + " ")
	cases := []struct {
		name string
		col  int
		want int
	}{
		{"prompt cell", 0, 0},
		{"first text cell", promptW, 0},
		{"third text cell", promptW + 2, 2},
		{"cell after the text", promptW + 4, 4},
		{"far past the text", promptW + 40, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var mouse []MouseEvent
			s, _ := modeSession(t, streamTestEngine{
				currentURL: "a.io",
				sendMouse:  func(ev MouseEvent) { mouse = append(mouse, ev) },
			})
			s.handleKey(keyEvent{b: keyCtrlL})
			if s.barMode != barModeEdit {
				t.Fatalf("Ctrl+L did not open the editor: mode %d", s.barMode)
			}
			if s.editPromptW != promptW {
				t.Fatalf("recorded prompt width = %d, want %d", s.editPromptW, promptW)
			}

			s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: c.col, Row: barRow})

			if s.barMode != barModeEdit {
				t.Fatalf("the click closed the editor: mode %d", s.barMode)
			}
			if s.editor.cursor != c.want {
				t.Fatalf("click at column %d = cursor %d, want %d", c.col, s.editor.cursor, c.want)
			}
			if len(mouse) != 0 {
				t.Fatalf("an editor click reached the page: %+v", mouse)
			}
			if s.dragOnPage {
				t.Fatal("an editor press armed the page pointer capture")
			}
		})
	}
}

// TestEditModePageClickStillCancels pins what a click outside the bar row does
// while the editor is open: it cancels the editor without navigating, and page
// input keeps working once the editor has closed.
func TestEditModePageClickStillCancels(t *testing.T) {
	var mouse []MouseEvent
	var opened []string
	s, _ := modeSession(t, streamTestEngine{
		currentURL: "a.io",
		openURL:    func(u string) { opened = append(opened, u) },
		sendMouse:  func(ev MouseEvent) { mouse = append(mouse, ev) },
	})
	s.handleKey(keyEvent{b: keyCtrlL})

	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 10, Row: 5})
	if s.barMode != barModeChrome || s.editor != nil {
		t.Fatalf("a page click did not cancel the editor: mode %d", s.barMode)
	}
	if len(opened) != 0 {
		t.Fatalf("cancelling navigated: %v", opened)
	}
	if len(mouse) != 0 {
		t.Fatalf("the cancelling click also reached the page: %+v", mouse)
	}

	// The next page press is ordinary page input again.
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 10, Row: 5})
	if len(mouse) != 1 || mouse[0].Action != MouseActionPress {
		t.Fatalf("page press after the cancel = %+v, want one forwarded press", mouse)
	}
}

// TestFPSCommandTogglesSegment pins the menu's fps command: activating it shows
// the bar's fps segment on a session the switch left off, arming a meter so the
// badge has rates, and activating it again hides the segment while keeping the
// meter. Each activation closes the menu, so the user sees the effect.
func TestFPSCommandTogglesSegment(t *testing.T) {
	s, _ := modeSession(t, streamTestEngine{currentURL: "https://example.org/"})
	if s.fpsBadgeShown() || s.fps != nil {
		t.Fatal("the badge starts shown on a session with no timing switch")
	}
	showAt := menuIndex(t, false, barCommandShowFPS)

	s.handleKey(keyEvent{act: actionOpenMenu})
	s.menuSel = showAt
	if quit := s.handleKey(keyEvent{b: keyEnter}); quit {
		t.Fatal("the fps command quit")
	}
	if !s.fpsBadgeShown() {
		t.Fatal("the fps command did not show the segment")
	}
	if s.fps == nil {
		t.Fatal("showing the badge did not arm a meter, so it has no rates to report")
	}
	if s.barMode != barModeChrome {
		t.Fatalf("the fps command left the menu open: mode %d", s.barMode)
	}
	if _, ok := s.barLay.segment(barSegmentFPS); !ok {
		t.Fatal("the repaint after showing has no fps span")
	}

	meter := s.fps
	s.handleKey(keyEvent{act: actionOpenMenu})
	s.menuSel = menuIndex(t, true, barCommandHideFPS)
	s.handleKey(keyEvent{b: keyEnter})
	if s.fpsBadgeShown() {
		t.Fatal("the fps command did not hide the segment")
	}
	if s.fps != meter {
		t.Fatal("hiding the badge discarded the meter the quit summary reads")
	}
	if _, ok := s.barLay.segment(barSegmentFPS); ok {
		t.Fatal("the repaint after hiding still has an fps span")
	}
}

// TestFPSCommandLabelReflectsState pins the label: it names the action, so a
// hidden segment offers to show it and a shown segment offers to hide it, and
// both labels are the same width so the menu row keeps its columns.
func TestFPSCommandLabelReflectsState(t *testing.T) {
	if got := barCommandNames(false, false, 0, false)[0]; got != barCommandShowFPS {
		t.Fatalf("hidden-state label = %q, want %q", got, barCommandShowFPS)
	}
	if got := barCommandNames(true, false, 0, false)[0]; got != barCommandHideFPS {
		t.Fatalf("shown-state label = %q, want %q", got, barCommandHideFPS)
	}
	if a, b := runewidth.StringWidth(barCommandShowFPS), runewidth.StringWidth(barCommandHideFPS); a != b {
		t.Fatalf("label widths differ (%d and %d), so the menu row shifts on a toggle", a, b)
	}

	// The menu row and its spans are identical apart from the one word, so a
	// click lands on the same item in either state.
	shown, shownSpans := renderBarMenu(60, barCommandNames(true, false, 0, false), 0)
	hidden, hiddenSpans := renderBarMenu(60, barCommandNames(false, false, 0, false), 0)
	if len(shownSpans) != len(hiddenSpans) {
		t.Fatalf("menu spans = %d shown and %d hidden, want the same", len(shownSpans), len(hiddenSpans))
	}
	for i := range shownSpans {
		if shownSpans[i] != hiddenSpans[i] {
			t.Fatalf("menu span %d moved: %+v shown, %+v hidden", i, shownSpans[i], hiddenSpans[i])
		}
	}
	if runewidth.StringWidth(shown) != runewidth.StringWidth(hidden) {
		t.Fatalf("menu row widths differ: %q and %q", shown, hidden)
	}
}

// TestBracketedPasteIsSessionWide pins the paste mode as session state, not
// mode state: the enable and disable are the DEC 2004 pair, and every teardown
// emits the disable whether or not a frame drew, so a normal quit, a signal,
// and a startup error all leave the shell with paste markers off.
func TestBracketedPasteIsSessionWide(t *testing.T) {
	if enableBracketedPaste != "\x1b[?2004h" || disableBracketedPaste != "\x1b[?2004l" {
		t.Fatalf("paste mode pair = %q/%q, want ?2004h/?2004l",
			enableBracketedPaste, disableBracketedPaste)
	}
	for _, drawn := range []bool{true, false} {
		for _, rows := range []int{24, 1, 0} {
			if got := exitTerminal(rows, drawn, false, true, false); !strings.Contains(got, disableBracketedPaste) {
				t.Fatalf("exitTerminal(%d, %t) = %q, want it to contain %q",
					rows, drawn, got, disableBracketedPaste)
			}
		}
	}
}

// TestEditModePasteAndRunes pins the editor's paste and rune input: a
// bracketed paste inserts as one unit with newlines stripped, and an
// assembled UTF-8 rune inserts at the cursor.
func TestEditModePasteAndRunes(t *testing.T) {
	s, _ := modeSession(t, streamTestEngine{})
	s.handleKey(keyEvent{b: keyCtrlL})
	s.handleKey(keyEvent{b: keyCtrlU})
	s.handleKey(keyEvent{paste: "exam\nple.org"})
	s.handleKey(keyEvent{r: 'é'})
	if got := s.editor.String(); got != "example.orgé" {
		t.Fatalf("editor text = %q, want the paste and the rune inserted", got)
	}
}

// menuIndex returns the menu index of the command labelled name for the given
// fps state, so a test addresses items by label and does not break when the
// registry gains an entry.
func menuIndex(t *testing.T, fpsShown bool, name string) int {
	t.Helper()
	for i, n := range barCommandNames(fpsShown, false, 0, false) {
		if n == name {
			return i
		}
	}
	t.Fatalf("menu has no %q command: %v", name, barCommandNames(fpsShown, false, 0, false))
	return 0
}

// TestMenuModeKeyboard pins the keyboard menu: Alt+F opens it, Tab and the
// arrows move the highlight with wrap, Enter activates About (the version
// line with the browser product), Esc closes each mode, and Enter on Quit
// quits through the command registry.
func TestMenuModeKeyboard(t *testing.T) {
	s, _ := modeSession(t, streamTestEngine{browserVersion: "Chromium 138.0.7204.49"})
	n := len(barCommandNames(false, false, 0, false))

	s.handleKey(keyEvent{act: actionOpenMenu})
	if s.barMode != barModeMenu || s.menuSel != 0 {
		t.Fatalf("Alt+F did not open the menu: mode %d sel %d", s.barMode, s.menuSel)
	}

	s.handleKey(keyEvent{b: keyTab})
	if s.menuSel != 1 {
		t.Fatalf("Tab moved the highlight to %d, want 1", s.menuSel)
	}
	// Right from the last item wraps to the first, and Left from the first wraps
	// back to the last, whatever the registry length is.
	s.menuSel = n - 1
	s.handleKey(keyEvent{scroll: ScrollRight})
	if s.menuSel != 0 {
		t.Fatalf("Right did not wrap the highlight: sel %d", s.menuSel)
	}
	s.handleKey(keyEvent{scroll: ScrollLeft})
	if s.menuSel != n-1 {
		t.Fatalf("Left did not wrap backwards: sel %d, want %d", s.menuSel, n-1)
	}

	// Enter on About swaps to the version line.
	s.menuSel = menuIndex(t, s.fpsBadgeShown(), "About")
	if quit := s.handleKey(keyEvent{b: keyEnter}); quit {
		t.Fatal("About quit")
	}
	if s.barMode != barModeAbout {
		t.Fatalf("About did not open: mode %d", s.barMode)
	}
	out := s.tty.(interface{ String() string }).String()
	if !strings.Contains(out, "Nyala dev") || !strings.Contains(out, "Chromium 138") {
		t.Fatalf("about repaint missing the versions: %q", out)
	}
	s.handleKey(keyEvent{b: keyEsc})
	if s.barMode != barModeChrome {
		t.Fatalf("Esc did not close About: mode %d", s.barMode)
	}

	// Enter on Quit ends the session.
	s.handleKey(keyEvent{act: actionOpenMenu})
	s.menuSel = menuIndex(t, s.fpsBadgeShown(), "Quit")
	if quit := s.handleKey(keyEvent{b: keyEnter}); !quit {
		t.Fatal("Quit did not quit")
	}
}

// TestHandleMouseBarChrome pins chrome bar-row dispatch: a press on each nav
// button forwards its SendNav action and holds the button bold until the
// release, the URL region opens the editor, ☰ opens the menu, and a page-row
// event still forwards to the engine.
func TestHandleMouseBarChrome(t *testing.T) {
	var navs []NavAction
	var forwarded []MouseEvent
	s, st := modeSession(t, streamTestEngine{
		sendNav:   func(a NavAction) { navs = append(navs, a) },
		sendMouse: func(ev MouseEvent) { forwarded = append(forwarded, ev) },
	})
	barRow := st.Rows - 1 // 0-based bar row
	s.repaintBar()        // lay out the chrome spans

	press := func(kind barSegmentKind) MouseEvent {
		t.Helper()
		seg, ok := s.barLay.segment(kind)
		if !ok {
			t.Fatalf("segment %d missing", kind)
		}
		return MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: seg.col - 1, Row: barRow}
	}

	wantNavs := []NavAction{NavBack, NavForward, NavReload, NavHome}
	for i, kind := range []barSegmentKind{barSegmentBack, barSegmentForward, barSegmentReload, barSegmentHome} {
		if quit := s.handleMouse(press(kind)); quit {
			t.Fatalf("nav press %d quit", kind)
		}
		if len(navs) != i+1 || navs[i] != wantNavs[i] {
			t.Fatalf("navs = %v, want %v", navs, wantNavs[:i+1])
		}
		if !s.pressedSet || s.pressed != kind {
			t.Fatalf("press feedback not set for %d", kind)
		}
		s.handleMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonLeft, Col: 0, Row: barRow})
		if s.pressedSet {
			t.Fatal("release did not clear the press feedback")
		}
	}

	// The URL region enters edit mode.
	s.handleMouse(press(barSegmentURL))
	if s.barMode != barModeEdit {
		t.Fatalf("URL click did not enter edit mode: mode %d", s.barMode)
	}
	// A page-region press cancels the editor and never reaches the engine.
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 5})
	if s.barMode != barModeChrome || len(forwarded) != 0 {
		t.Fatalf("page click during edit: mode %d, forwarded %v", s.barMode, forwarded)
	}

	// ☰ opens the menu.
	s.repaintBar()
	s.handleMouse(press(barSegmentMenu))
	if s.barMode != barModeMenu {
		t.Fatalf("menu click did not enter menu mode: mode %d", s.barMode)
	}
	s.handleKey(keyEvent{b: keyEsc})

	// A page-row event in chrome forwards to the engine.
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 5})
	if len(forwarded) != 1 || forwarded[0].Row != 5 {
		t.Fatalf("page press forwards = %v, want the row-5 press", forwarded)
	}
}

// indicatorSession builds a synchronous-dispatch session over the enabled
// backends with the bar drawn once, and returns the session, the state, the
// indicator's 0-based column, and the forwarded mouse events, so an indicator
// test can click the segment and assert nothing reached the page.
func indicatorSession(t *testing.T, enabled []Backend) (*streamSession, *State, int, *[]MouseEvent) {
	t.Helper()
	st := NewState(80, 24)
	st.SetEnabled(enabled)
	var forwarded []MouseEvent
	eng := streamTestEngine{sendMouse: func(ev MouseEvent) { forwarded = append(forwarded, ev) }}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	s := dispatchSession(eng, &st)
	s.ctl = newControl(eng, done)
	s.repaintBar()

	seg, ok := s.barLay.segment(barSegmentIndicator)
	if !ok {
		t.Fatal("indicator segment missing")
	}
	return s, &st, seg.col - 1, &forwarded
}

// TestHandleMouseIndicatorCycles pins backend-indicator clicks across buttons,
// directions, wrap, unavailable-backend skipping, release idempotence, and
// page-forward isolation.
func TestHandleMouseIndicatorCycles(t *testing.T) {
	cases := []struct {
		name    string
		enabled []Backend
		button  MouseButton
		want    []Backend
	}{
		{"left cycles forward", []Backend{BackendKitty, BackendSixel, BackendBlock}, MouseButtonLeft, []Backend{BackendSixel, BackendBlock, BackendKitty}},
		{"middle cycles forward", []Backend{BackendKitty, BackendSixel, BackendBlock}, MouseButtonMiddle, []Backend{BackendSixel, BackendBlock, BackendKitty}},
		{"right cycles reverse", []Backend{BackendKitty, BackendSixel, BackendBlock}, MouseButtonRight, []Backend{BackendBlock, BackendSixel, BackendKitty}},
		{"right skips unavailable", []Backend{BackendKitty, BackendBlock}, MouseButtonRight, []Backend{BackendBlock, BackendKitty, BackendBlock}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, st, col, forwarded := indicatorSession(t, tc.enabled)
			barRow := st.Rows - 1
			for i, w := range tc.want {
				s.handleMouse(MouseEvent{Action: MouseActionPress, Button: tc.button, Col: col, Row: barRow})
				if st.Backend != w {
					t.Fatalf("step %d = %v, want %v", i, st.Backend, w)
				}
				// The matching release must not cycle again.
				s.handleMouse(MouseEvent{Action: MouseActionRelease, Button: tc.button, Col: col, Row: barRow})
				if st.Backend != w {
					t.Fatalf("release after step %d cycled again to %v", i, st.Backend)
				}
			}
			if len(*forwarded) != 0 {
				t.Fatalf("indicator click reached the page: %+v", *forwarded)
			}
			if tc.button == MouseButtonRight {
				s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonRight, Col: 10, Row: 5})
				if len(*forwarded) != 1 || (*forwarded)[0].Button != MouseButtonRight {
					t.Fatalf("page right press = %+v, want one forwarded right press", *forwarded)
				}
			}
		})
	}
}

// TestHandleMouseColourBadgeCycles pins the badge click actions to the colour
// key actions: left steps forwards like Alt+C, right steps backwards like
// Alt+Shift+C, and neither action changes the separate Alt+P palette policy.
func TestHandleMouseColourBadgeCycles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		button MouseButton
		want   ColourMode
	}{
		{"left forwards", MouseButtonLeft, ColourXTerm256},
		{"right reverses", MouseButtonRight, ColourXTermGrey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewState(80, 24)
			st.Backend = BackendBlock
			st.Colour = ColourTrue
			st.paletteQueryOK = true
			var forwarded []MouseEvent
			eng := streamTestEngine{sendMouse: func(ev MouseEvent) { forwarded = append(forwarded, ev) }}
			done := make(chan struct{})
			defer close(done)
			s := dispatchSession(eng, &st)
			s.ctl = newControl(eng, done)
			s.repaintBar()

			seg, ok := s.barLay.segment(barSegmentColour)
			if !ok {
				t.Fatal("colour badge segment missing")
			}
			barRow := st.Rows - 1
			s.handleMouse(MouseEvent{Action: MouseActionPress, Button: tc.button, Col: seg.col - 1, Row: barRow})
			if st.Colour != tc.want {
				t.Fatalf("colour badge press selected %v, want %v", st.Colour, tc.want)
			}
			if st.staticPaletteSelected {
				t.Fatal("colour badge press changed the Alt+P palette policy")
			}
			if !s.pressedSet || s.pressed != barSegmentColour {
				t.Fatal("colour badge press did not set press feedback")
			}
			s.handleMouse(MouseEvent{Action: MouseActionRelease, Button: tc.button, Col: seg.col - 1, Row: barRow})
			if st.Colour != tc.want || s.pressedSet {
				t.Fatalf("colour badge release changed colour to %v or kept press feedback", st.Colour)
			}
			if len(forwarded) != 0 {
				t.Fatalf("colour badge click reached the page: %+v", forwarded)
			}
		})
	}
}

// TestHandleMouseColourBadgeIsBlockOnly pins the same backend gate as Alt+C:
// a badge click under a graphics backend keeps the stored Block colour mode.
func TestHandleMouseColourBadgeIsBlockOnly(t *testing.T) {
	st := NewState(80, 24)
	st.Backend = BackendKitty
	st.Colour = ColourTrue
	s := dispatchSession(streamTestEngine{}, &st)
	s.repaintBar()
	seg, ok := s.barLay.segment(barSegmentColour)
	if !ok {
		t.Fatal("colour badge segment missing")
	}
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: seg.col - 1, Row: st.Rows - 1})
	if st.Colour != ColourTrue {
		t.Fatalf("graphics-backend badge click selected %v, want no change", st.Colour)
	}
}

// TestHandleMouseMenuSpans pins menu-mode mouse dispatch: a click on Quit
// activates it, ✕ closes back to chrome, a padding cell on the bar row does
// nothing, and a page-region click closes the menu without forwarding.
func TestHandleMouseMenuSpans(t *testing.T) {
	var forwarded []MouseEvent
	s, st := modeSession(t, streamTestEngine{
		sendMouse: func(ev MouseEvent) { forwarded = append(forwarded, ev) },
	})
	barRow := st.Rows - 1

	s.handleKey(keyEvent{act: actionOpenMenu})
	closeSpan, ok := menuSpan(s.modeSpans, barSpanClose)
	if !ok {
		t.Fatal("close span missing")
	}
	if quit := s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: closeSpan.col - 1, Row: barRow}); quit {
		t.Fatal("close click quit")
	}
	if s.barMode != barModeChrome {
		t.Fatalf("close click did not close the menu: mode %d", s.barMode)
	}

	s.handleKey(keyEvent{act: actionOpenMenu})
	quitSpan, ok := menuSpan(s.modeSpans, menuIndex(t, s.fpsBadgeShown(), "Quit"))
	if !ok {
		t.Fatal("Quit span missing")
	}
	pad := MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: quitSpan.col + quitSpan.width + 2, Row: barRow}
	if s.handleMouse(pad); s.barMode != barModeMenu {
		t.Fatalf("padding click changed the mode: %d", s.barMode)
	}
	if quit := s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: quitSpan.col - 1, Row: barRow}); !quit {
		t.Fatal("Quit click did not quit")
	}

	s.barMode = barModeMenu
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: 5, Row: 3})
	if s.barMode != barModeChrome || len(forwarded) != 0 {
		t.Fatalf("page click during menu: mode %d, forwarded %v", s.barMode, forwarded)
	}
}

// TestHandleMouseSideButtons pins the side buttons: a back or forward press
// on any row dispatches its history navigation, the release is inert, and
// neither forwards to the engine as a pointer event.
func TestHandleMouseSideButtons(t *testing.T) {
	var navs []NavAction
	var forwarded []MouseEvent
	s, _ := modeSession(t, streamTestEngine{
		sendNav:   func(a NavAction) { navs = append(navs, a) },
		sendMouse: func(ev MouseEvent) { forwarded = append(forwarded, ev) },
	})

	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonBack, Col: 10, Row: 5})
	s.handleMouse(MouseEvent{Action: MouseActionRelease, Button: MouseButtonBack, Col: 10, Row: 5})
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonForward, Col: 10, Row: 5})
	if len(navs) != 2 || navs[0] != NavBack || navs[1] != NavForward {
		t.Fatalf("side-button navs = %v, want [back forward]", navs)
	}
	if len(forwarded) != 0 {
		t.Fatalf("side buttons forwarded to the engine: %v", forwarded)
	}
}

// TestBarModesRefuseOneRowTerminal pins the invisible-modal guard: on a
// one-row terminal the bar cannot draw (appendBar emits nothing below two
// rows), so Ctrl+L and Alt+F must not enter a mode that would swallow keys
// with no visible feedback.
func TestBarModesRefuseOneRowTerminal(t *testing.T) {
	st := NewState(80, 1)
	s := dispatchSession(streamTestEngine{currentURL: "https://example.org/"}, &st)

	s.handleKey(keyEvent{b: keyCtrlL})
	if s.barMode != barModeChrome || s.editor != nil {
		t.Fatalf("Ctrl+L entered edit mode on a one-row terminal: mode %d", s.barMode)
	}
	s.handleKey(keyEvent{act: actionOpenMenu})
	if s.barMode != barModeChrome {
		t.Fatalf("Alt+F entered menu mode on a one-row terminal: mode %d", s.barMode)
	}
	if out := s.tty.(interface{ String() string }).String(); strings.Contains(out, showCursor) {
		t.Fatalf("refused edit entry still wrote terminal escapes: %q", out)
	}
}

// TestExitBarModeIfHidden pins the resize half of the invisible-modal guard:
// a shrink below two rows closes an open bar mode, and edit mode also hides the
// cursor again.
func TestExitBarModeIfHidden(t *testing.T) {
	s, st := modeSession(t, streamTestEngine{currentURL: "https://example.org/"})
	s.handleKey(keyEvent{b: keyCtrlL})
	if s.barMode != barModeEdit {
		t.Fatalf("Ctrl+L did not enter edit mode: %d", s.barMode)
	}

	st.Resize(80, 1)
	s.exitBarModeIfHidden()
	if s.barMode != barModeChrome || s.editor != nil {
		t.Fatalf("shrink kept the invisible edit mode open: mode %d", s.barMode)
	}
	out := s.tty.(interface{ String() string }).String()
	if !strings.Contains(out, hideCursor) {
		t.Fatalf("edit exit escapes missing from %q", out)
	}

	// The menu closes the same way, and a tall terminal keeps its mode.
	st.Resize(80, 24)
	s.handleKey(keyEvent{act: actionOpenMenu})
	st.Resize(80, 1)
	s.exitBarModeIfHidden()
	if s.barMode != barModeChrome {
		t.Fatalf("shrink kept the invisible menu open: mode %d", s.barMode)
	}
	st.Resize(80, 24)
	s.handleKey(keyEvent{act: actionOpenMenu})
	s.exitBarModeIfHidden()
	if s.barMode != barModeMenu {
		t.Fatalf("a tall terminal lost its menu mode: %d", s.barMode)
	}
}

// TestCurrentURLStripsControls pins the display boundary: a page-controlled
// URL with smuggled C0 or C1 bytes repaints without them, so the bar never
// hands the terminal an escape introducer inside its SGR run.
func TestCurrentURLStripsControls(t *testing.T) {
	s, _ := modeSession(t, streamTestEngine{currentURL: "https://e.org/\x1b]0;x\x07pq"})
	if got := s.currentURL(); got != "https://e.org/]0;xpq" {
		t.Fatalf("currentURL = %q, want control bytes stripped", got)
	}
}

// TabInfo describes one browser tab in multi-tab viewer tests.
type TabInfo struct {
	// ID is the target identifier for this tab.
	ID string
	// Title is the last recorded page title, empty when unset.
	Title string
	// URL is the last committed main-frame URL, falling back to the launch URL.
	URL string
}

// TabState holds a multi-tab test fixture snapshot for tabTestEngine.
type TabState struct {
	// Active is the zero-based index of the active tab, or -1 when no tabs exist.
	Active int
	// Count is the number of owned tabs.
	Count int
	// Tabs lists the owned tabs in stable display order.
	Tabs []TabInfo
}

type tabTestEngine struct {
	streamTestEngine
	state     TabState
	events    chan struct{}
	newTabs   int
	closes    int
	switches  []int
	canDetach bool
	detaches  int
	detachOK  bool
}

func (e *tabTestEngine) TabSummary() (activeID string, activeIndex, count int) {
	if e.state.Active >= 0 && e.state.Active < len(e.state.Tabs) {
		activeID = e.state.Tabs[e.state.Active].ID
	}
	return activeID, e.state.Active, e.state.Count
}
func (e *tabTestEngine) TabEvents() <-chan struct{} { return e.events }
func (e *tabTestEngine) NewTab(string) error        { e.newTabs++; return nil }
func (e *tabTestEngine) CloseTab() error            { e.closes++; return nil }
func (e *tabTestEngine) SwitchTab(delta int) error {
	e.switches = append(e.switches, delta)
	return nil
}
func (e *tabTestEngine) CanDetachTab() bool { return e.canDetach }
func (e *tabTestEngine) DetachTab() bool {
	e.detaches++
	return e.detachOK
}

// TestBarTabClicksMenuAndSwitchReset guards multi-tab viewer controls:
// barSegmentTabs left/right clicks cycle tabs, menu exposes tab commands while
// keeping Show FPS at index 0, Ctrl+W quits on the last tab, and tab switch
// resets Block diff, Sixel settle state, and open find mode without calling
// FindClear on the incoming tab.
func TestBarTabClicksMenuAndSwitchReset(t *testing.T) {
	findClears := 0
	eng := &tabTestEngine{
		streamTestEngine: streamTestEngine{
			currentURL: "https://tab1.example/",
			findClear:  func() { findClears++ },
		},
		state: TabState{
			Active: 0,
			Count:  2,
			Tabs: []TabInfo{
				{ID: "t1", URL: "https://tab1.example/"},
				{ID: "t2", URL: "https://tab2.example/"},
			},
		},
	}

	// Menu commands keep Show FPS at index 0 and gate Next/Detach/Close Tab on count > 1.
	if got := barCommandNames(false, true, 1, true); got[0] != barCommandShowFPS || !strings.Contains(strings.Join(got, ","), "New Tab") || strings.Contains(strings.Join(got, ","), "Next Tab") || strings.Contains(strings.Join(got, ","), "Detach Tab") {
		t.Fatalf("1-tab menu = %v, want Show FPS at 0 and New Tab only", got)
	}
	if got := barCommandNames(false, true, 2, false); got[0] != barCommandShowFPS || !strings.Contains(strings.Join(got, ","), "Next Tab,Close Tab") || strings.Contains(strings.Join(got, ","), "Detach Tab") {
		t.Fatalf("2-tab menu without detach = %v, want Show FPS at 0 plus Next Tab and Close Tab", got)
	}
	if got := barCommandNames(false, true, 2, true); got[0] != barCommandShowFPS || !strings.Contains(strings.Join(got, ","), "Next Tab,Detach Tab,Close Tab") {
		t.Fatalf("2-tab menu with detach = %v, want Show FPS at 0 plus Next Tab, Detach Tab, Close Tab", got)
	}

	st := NewState(80, 24)
	diff := &block.GridDiff{}
	st.SetDiff(diff)
	// Seed Block diff and Sixel settle state before switching.
	if err := st.RenderStreamFrame(render.Frame{Img: image.NewRGBA(image.Rect(0, 0, 16, 16))}, io.Discard); err != nil {
		t.Fatalf("seed diff: %v", err)
	}
	st.sixelBudget.limit = 1024
	st.sixelBudget.lastImg = image.NewRGBA(image.Rect(0, 0, 4, 4))

	out := &bytes.Buffer{}
	s := &streamSession{eng: eng, st: &st, tty: out, diff: diff, lastActiveTabID: "t1", lastTabCount: 2}
	s.firstDrawn.Store(true)
	s.repaintBar()

	seg, ok := s.barLay.segment(barSegmentTabs)
	if !ok {
		t.Fatal("barSegmentTabs missing with 2 tabs")
	}
	barRow := st.Rows - 1
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: seg.col - 1, Row: barRow})
	s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonRight, Col: seg.col - 1, Row: barRow})
	if len(eng.switches) != 2 || eng.switches[0] != 1 || eng.switches[1] != -1 {
		t.Fatalf("tab click switches = %v, want [1 -1]", eng.switches)
	}

	// Open find mode, then simulate an active tab switch via tabEvents.
	s.enterFind()
	out.Reset()
	eng.state.Active = 1
	eng.currentURL = "https://tab2.example/"
	if !s.handleTabChange(true) {
		t.Fatal("handleTabChange did not detect active tab switch")
	}
	if s.barMode != barModeChrome || s.editor != nil {
		t.Fatalf("tab switch left find mode open: mode %d", s.barMode)
	}
	if findClears != 0 {
		t.Fatalf("tab switch called FindClear %d times, want 0", findClears)
	}
	if st.sixelSettleNeeded() {
		t.Fatal("tab switch did not clear Sixel settle state")
	}
	if !strings.Contains(out.String(), sgrReset+clearScreen) || !strings.Contains(out.String(), "[2/2]") {
		t.Fatalf("tab switch output missing clear or [2/2]: %q", out.String())
	}

	// Closing with 1 remaining tab quits cleanly instead of calling CloseTab.
	eng.state = TabState{Active: 0, Count: 1, Tabs: []TabInfo{{ID: "t2"}}}
	if !s.handleKey(keyEvent{b: keyCtrlW}) {
		t.Fatal("Ctrl+W on last tab did not request quit")
	}
	if eng.closes != 0 {
		t.Fatalf("Ctrl+W on last tab called CloseTab %d times, want 0", eng.closes)
	}

	// Alt+D detaches only when canDetach is true and at least two tabs exist.
	twoTabs := TabState{Active: 0, Count: 2, Tabs: []TabInfo{{ID: "t1"}, {ID: "t2"}}}
	eng.state = twoTabs
	eng.canDetach = false
	s.handleKey(keyEvent{act: actionDetachTab})
	if eng.detaches != 0 {
		t.Fatalf("Alt+D with canDetach=false called DetachTab %d times, want 0", eng.detaches)
	}
	eng.canDetach = true
	eng.state = TabState{Active: 0, Count: 1, Tabs: []TabInfo{{ID: "t2"}}}
	s.handleKey(keyEvent{act: actionDetachTab})
	if eng.detaches != 0 {
		t.Fatalf("Alt+D with 1 tab called DetachTab %d times, want 0", eng.detaches)
	}
	eng.state = twoTabs
	s.handleKey(keyEvent{act: actionDetachTab})
	if eng.detaches != 1 {
		t.Fatalf("Alt+D with 2 tabs called DetachTab %d times, want 1", eng.detaches)
	}
}

// TestRenderBarMenuNarrowWindow pins narrow-pane menu windowing for multi-tab
// sessions: when the full command list exceeds the terminal width, every item
// remains reachable with its real command index, its highlight stays visible,
// overflow markers indicate hidden sides, and the ✕ close button stays anchored.
func TestRenderBarMenuNarrowWindow(t *testing.T) {
	names := barCommandNames(false, true, 2, false)
	for _, cols := range []int{55, 35} {
		for sel, name := range names {
			content, spans := renderBarMenu(cols, names, sel)
			if w := runewidth.StringWidth(content); w != cols {
				t.Fatalf("cols=%d sel=%d (%s) width = %d, want %d", cols, sel, name, w, cols)
			}
			if !strings.Contains(content, " "+name+" ") {
				t.Fatalf("cols=%d sel=%d (%s) row %q missing selected item", cols, sel, name, content)
			}
			sp, ok := menuSpan(spans, sel)
			if !ok {
				t.Fatalf("cols=%d sel=%d (%s) missing click span in %+v", cols, sel, name, spans)
			}
			if got, ok := spanAt(spans, sp.col); !ok || got != sel {
				t.Fatalf("cols=%d sel=%d spanAt(%d) = (%d, %v), want (%d, true)", cols, sel, sp.col, got, ok, sel)
			}
			closeSpan, ok := menuSpan(spans, barSpanClose)
			if !ok || closeSpan.col+closeSpan.width-1 != cols {
				t.Fatalf("cols=%d sel=%d close span = (%+v, %v), want anchored at %d", cols, sel, closeSpan, ok, cols)
			}
		}
	}

	// At 35 cols with 2 tabs, a middle selection shows overflow markers on both
	// sides and neither marker resolves as a command span.
	mid, midSpans := renderBarMenu(35, names, 3)
	if !strings.HasPrefix(mid, " "+barEllipsis+" "+barSeparator) {
		t.Fatalf("middle window %q missing left overflow marker", mid)
	}
	if !strings.Contains(mid, barSeparator+" "+barEllipsis+" ") {
		t.Fatalf("middle window %q missing right overflow marker", mid)
	}
	if _, ok := spanAt(midSpans, 2); ok {
		t.Fatal("left overflow marker resolved to a clickable span")
	}

	// End-to-end session check on a 55-column split with two tabs: wrapping Left
	// from item 0 highlights Quit visibly and clicking its span quits.
	eng := &tabTestEngine{
		state: TabState{
			Active: 0,
			Count:  2,
			Tabs:   []TabInfo{{ID: "t1"}, {ID: "t2"}},
		},
	}
	st := NewState(55, 24)
	out := &bytes.Buffer{}
	s := &streamSession{eng: eng, st: &st, tty: out}
	s.handleKey(keyEvent{act: actionOpenMenu})
	out.Reset()
	s.handleKey(keyEvent{scroll: ScrollLeft})
	if !strings.Contains(out.String(), "\x1b[1m Quit \x1b[22m") {
		t.Fatalf("wrapping Left on 55-col menu did not bold Quit: %q", out.String())
	}
	quitSpan, ok := menuSpan(s.modeSpans, len(names)-1)
	if !ok {
		t.Fatalf("Quit span missing after wrap on 55-col menu: %+v", s.modeSpans)
	}
	if quit := s.handleMouse(MouseEvent{Action: MouseActionPress, Button: MouseButtonLeft, Col: quitSpan.col - 1, Row: st.Rows - 1}); !quit {
		t.Fatal("clicking windowed Quit span did not quit")
	}
}
