package integration

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// helpBlock is one element of a help section after its heading: a paragraph's
// text, or a definition list's rows as key sequences and descriptions.
type helpBlock struct {
	Tag  string    `json:"tag"`
	Text string    `json:"text"`
	Rows []helpRow `json:"rows"`
}

type helpRow struct {
	Keys        []string `json:"keys"`
	Description string   `json:"description"`
}

// helpSectionBlocksJS returns the blocks between the help heading named by its
// argument and the next heading, in document order.
const helpSectionBlocksJS = `(title => {
	const norm = s => s.replace(/\s+/g, ' ').trim();
	const heading = Array.from(document.querySelectorAll('dialog :is(h2, h3, h4)')).find(h => norm(h.textContent) === title);
	const blocks = [];
	for (let e = heading?.nextElementSibling; e && !e.matches('h2, h3, h4'); e = e.nextElementSibling) {
		const block = { tag: e.tagName.toLowerCase(), text: norm(e.textContent), rows: [] };
		if (e.tagName === 'DL') {
			block.rows = Array.from(e.querySelectorAll('dt')).map(dt => {
				const dd = dt.nextElementSibling;
				return {
					keys: Array.from(dt.querySelectorAll('kbd')).map(k => norm(k.textContent)),
					description: dd?.tagName === 'DD' ? norm(dd.textContent) : '',
				};
			});
		}
		blocks.push(block);
	}
	return blocks;
})`

func TestBrowser_HelpKeyboardSectionScopesShortcutsByPage(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)

			blocks := evalJS[[]helpBlock](s, helpSectionBlocksJS+`('Keyboard')`)

			require.Len(t, blocks, 4, "Keyboard holds an intro, the search-page list, an intro and the every-page list: %+v", blocks)
			assert.Equal(t, "p", blocks[0].Tag)
			assert.Equal(t, "On the search page:", blocks[0].Text)
			assert.Equal(t, "dl", blocks[1].Tag)
			var searchKeys [][]string
			for _, row := range blocks[1].Rows {
				searchKeys = append(searchKeys, row.Keys)
			}
			assert.Equal(t, [][]string{{"/"}, {"↑", "↓"}, {"Enter"}, {"Tab"}, {"Backspace"}, {"Esc"}}, searchKeys,
				"the search-page list holds only the search box shortcuts")
			assert.Equal(t, "p", blocks[2].Tag)
			assert.Equal(t, "On every page:", blocks[2].Text)
			assert.Equal(t, "dl", blocks[3].Tag)
			assert.Equal(t, []helpRow{
				{Keys: []string{"?"}, Description: "Open this help"},
				{Keys: []string{"Esc"}, Description: "Close this help"},
			}, blocks[3].Rows)
		})
	}
}

// helpOpener opens the help dialog in one way and says where focus belongs after it closes.
type helpOpener struct {
	name string
	// open opens the dialog and returns JS that is true once focus is back where it belongs.
	open func(t *testing.T, s *browserSession) (restoredJS string)
}

func helpOpeners() []helpOpener {
	return []helpOpener{
		{name: "Help button", open: func(_ *testing.T, s *browserSession) string {
			s.requireHelpButton()
			s.run(chromedp.Click(chromedp.Search(helpButtonXPath)))
			return `document.activeElement === document.getElementById('helpOpen')`
		}},
		{name: "question mark", open: func(_ *testing.T, s *browserSession) string {
			s.run(chromedp.Focus(chromedp.CSS(`#themeToggle`)))
			s.run(chromedp.KeyEvent("?"))
			// Focus may go back to the toggle or to the body; it must not stay on an element that is gone or hidden.
			return `(() => {
				const a = document.activeElement;
				return a === document.body || (a !== null && a.isConnected && a.checkVisibility() && a.closest('dialog') === null);
			})()`
		}},
	}
}

func helpClosers() []struct {
	name  string
	close func(t *testing.T, s *browserSession)
} {
	return []struct {
		name  string
		close func(t *testing.T, s *browserSession)
	}{
		{name: "Escape", close: func(_ *testing.T, s *browserSession) { s.run(chromedp.KeyEvent(kb.Escape)) }},
		{name: "close button", close: func(_ *testing.T, s *browserSession) {
			s.run(chromedp.Click(chromedp.Search(helpCloseXPath)))
		}},
		{name: "backdrop click", close: func(t *testing.T, s *browserSession) {
			point := evalJS[[]float64](s, `(() => {
				const r = document.querySelector('dialog').getBoundingClientRect();
				const x = 4, y = window.innerHeight - 4;
				return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom ? [] : [x, y];
			})()`)
			require.Len(t, point, 2, "the viewport corner must lie outside the panel")
			s.run(chromedp.MouseClickXY(point[0], point[1]))
		}},
	}
}

func TestBrowser_HelpPanelReturnsFocusToItsOpener(t *testing.T) {
	for _, page := range helpPages() {
		for _, opener := range helpOpeners() {
			for _, closer := range helpClosers() {
				t.Run(page.name+"/"+opener.name+"/"+closer.name, func(t *testing.T) {
					s := startBrowserSession(t)
					page.open(s)
					restoredJS := opener.open(t, s)
					s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)

					closer.close(t, s)
					s.waitUntilWithin(requestCountDeadline, helpDialogShutJS)

					assert.True(t, evalJS[bool](s, restoredJS), "focus after closing is on %s",
						evalJS[string](s, `(a => a ? a.tagName + '#' + a.id + '.' + a.className : 'null')(document.activeElement)`))
				})
			}
		}
	}
}

func TestBrowser_QuestionMarkWithModifierDoesNotOpenHelp(t *testing.T) {
	modifiers := []struct {
		name     string
		modifier chromedp.Modifier
	}{
		{name: "Ctrl", modifier: chromedp.ModifierCtrl},
		{name: "Meta", modifier: chromedp.ModifierMeta},
		{name: "Alt", modifier: chromedp.ModifierAlt},
	}
	for _, page := range helpPages() {
		for _, m := range modifiers {
			t.Run(page.name+"/"+m.name, func(t *testing.T) {
				s := startBrowserSession(t)
				page.open(s)
				s.requireHelpButton()
				s.run(chromedp.Evaluate[chromedp.Void](`document.activeElement?.blur()`))

				s.run(chromedp.KeyEvent("?", chromedp.KeyModifiers(m.modifier)))

				assert.True(t, evalJS[bool](s, helpDialogShutJS), "%s+? must not open help", m.name)
			})
		}
	}
}

func TestBrowser_QuestionMarkWhileHelpIsOpenKeepsOneOpenDialog(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)
			s.requireHelpButton()
			s.run(chromedp.Evaluate[chromedp.Void](`window.__helpErrors = [];
				window.addEventListener('error', e => window.__helpErrors.push(String(e.message)));
				window.addEventListener('unhandledrejection', e => window.__helpErrors.push(String(e.reason)));`))
			s.run(chromedp.Click(chromedp.Search(helpButtonXPath)))
			s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)

			s.run(chromedp.KeyEvent("?"))

			assert.True(t, evalJS[bool](s, helpDialogOpenJS), "the help panel stays open")
			assert.Equal(t, 1, evalJS[int](s, `document.querySelectorAll('dialog[open]').length`), "exactly one dialog is open")
			assert.Empty(t, evalJS[[]string](s, `window.__helpErrors`), "pressing ? again raises no error")
		})
	}
}

func TestBrowser_SlashWhileHelpIsOpenLeavesSearchBoxUnfocused(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.requireHelpButton()
	s.run(chromedp.Click(chromedp.Search(helpButtonXPath)))
	s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)

	s.run(chromedp.KeyEvent("/"))

	assert.True(t, evalJS[bool](s, helpDialogOpenJS), "the help panel stays open")
	assert.False(t, evalJS[bool](s, `document.activeElement === document.getElementById('searchQuery')`),
		"/ must not move focus to the search box behind the modal help panel")
	assert.Equal(t, "", evalJS[string](s, `document.getElementById('searchQuery').value`), "/ is not typed into the search box")
}
