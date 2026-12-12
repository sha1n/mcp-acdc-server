package integration

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	helpButtonXPath  = `//header//button[normalize-space()="Help"]`
	helpCloseXPath   = `//dialog//button[starts-with(@aria-label, "Close") or starts-with(normalize-space(), "Close")]`
	helpDialogOpenJS = `(() => { const d = document.querySelector('dialog'); return d !== null && d.open && d.matches(':modal'); })()`
	helpDialogShutJS = `(() => { const d = document.querySelector('dialog'); return d !== null && !d.open; })()`
)

// requireHelpButton fails at once when the static Help button is missing,
// instead of waiting out the browser timeout.
func (s *browserSession) requireHelpButton() {
	s.t.Helper()
	require.True(s.t, evalJS[bool](s, `document.evaluate('`+helpButtonXPath+`', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue?.checkVisibility() === true`),
		"the top bar has no visible Help button")
}

// helpPage is a page that carries the Help button and help panel.
type helpPage struct {
	name string
	open func(s *browserSession)
}

func helpPages() []helpPage {
	return []helpPage{
		{name: "search page", open: func(s *browserSession) { s.openSearchPage() }},
		{name: "document page", open: func(s *browserSession) {
			s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
			s.waitForDocumentState("ready")
		}},
	}
}

func TestBrowser_HelpButtonSitsLeftOfThemeToggle(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)

			s.requireHelpButton()
			assert.True(t, evalJS[bool](s, `(() => {
				const help = document.evaluate('`+helpButtonXPath+`', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue;
				const theme = document.getElementById('themeToggle');
				return help.getBoundingClientRect().right <= theme.getBoundingClientRect().left
					&& (help.compareDocumentPosition(theme) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
			})()`), "the Help button comes before and left of the theme toggle")
			assert.True(t, evalJS[bool](s, helpDialogShutJS), "the help panel starts closed")
		})
	}
}

func TestBrowser_HelpPanelListsItsSections(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)
			s.requireHelpButton()

			s.run(chromedp.Click(chromedp.Search(helpButtonXPath)))
			s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)

			headings := evalJS[[]string](s, `Array.from(document.querySelectorAll('dialog :is(h2, h3, h4)'))
				.map(h => h.textContent.trim())
				.filter(t => ['Queries', 'Label filters', 'Results', 'Keyboard'].includes(t))`)
			assert.Equal(t, []string{"Queries", "Label filters", "Results", "Keyboard"}, headings)
		})
	}
}

func TestBrowser_HelpPanelContentIsTheSameOnBothPages(t *testing.T) {
	s := startBrowserSession(t)
	texts := map[string]string{}
	for _, page := range helpPages() {
		page.open(s)
		texts[page.name] = evalJS[string](s, `document.querySelector('dialog')?.textContent.replace(/\s+/g, ' ').trim() ?? ''`)
	}

	require.NotEmpty(t, texts["search page"])
	assert.Equal(t, texts["search page"], texts["document page"], "the document page shows the same help panel")
}

func TestBrowser_HelpPanelDescribesResults(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)

			description := evalJS[string](s, `(() => {
				const heading = Array.from(document.querySelectorAll('dialog :is(h2, h3, h4)'))
					.find(h => h.textContent.trim() === 'Results');
				const p = heading?.nextElementSibling;
				return p?.tagName === 'P' ? p.textContent.trim().replace(/\s+/g, ' ') : '';
			})()`)
			assert.Equal(t, "Each result is one chunk of a document, usually a section, so a document can appear more than once. "+
				"Click a result’s title to preview its chunk; Open document shows the full document at that section. "+
				"Label counts are numbers of chunks.", description)
		})
	}
}

func TestBrowser_HelpPanelCloses(t *testing.T) {
	cases := []struct {
		name  string
		close func(t *testing.T, s *browserSession)
	}{
		{name: "Escape", close: func(_ *testing.T, s *browserSession) {
			s.run(chromedp.KeyEvent(kb.Escape))
		}},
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
	for _, page := range helpPages() {
		for _, tc := range cases {
			t.Run(page.name+"/"+tc.name, func(t *testing.T) {
				s := startBrowserSession(t)
				page.open(s)
				s.requireHelpButton()
				s.run(chromedp.Click(chromedp.Search(helpButtonXPath)))
				s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)

				tc.close(t, s)

				s.waitUntilWithin(requestCountDeadline, helpDialogShutJS)
			})
		}
	}
}

func TestBrowser_QuestionMarkOpensHelpOutsideTextFields(t *testing.T) {
	for _, page := range helpPages() {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			page.open(s)
			s.run(chromedp.Evaluate[chromedp.Void](`document.activeElement?.blur()`))

			s.run(chromedp.KeyEvent("?"))

			s.waitUntilWithin(requestCountDeadline, helpDialogOpenJS)
		})
	}
}

func TestBrowser_QuestionMarkTypedInSearchBoxDoesNotOpenHelp(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.requireHelpButton()
	s.run(chromedp.Focus(chromedp.CSS(`#searchQuery`)))

	s.run(chromedp.KeyEvent("?"))

	s.waitUntil(`document.getElementById('searchQuery').value === '?'`)
	assert.True(t, evalJS[bool](s, helpDialogShutJS), "typing ? in the search box must not open help")
}

func TestBrowser_HelpPanelDescribesExactPhrase(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()

	description := evalJS[string](s, `(() => {
		const term = Array.from(document.querySelectorAll('dialog dt'))
			.find(dt => dt.textContent.trim() === '"release notes"');
		const dd = term?.nextElementSibling;
		return dd?.tagName === 'DD' ? dd.textContent.trim().replace(/\s+/g, ' ') : '';
	})()`)
	assert.Equal(t, "Exact phrase: the words must appear together, in this order. The last word also matches longer words that start with it.", description)
}
