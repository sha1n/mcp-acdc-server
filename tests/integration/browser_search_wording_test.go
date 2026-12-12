package integration

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowser_SearchPageHeaderAndSearchBoxWording(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()

	headings := evalJS[[]string](s, `Array.from(document.querySelectorAll('h1')).map(h => h.textContent.trim())`)
	assert.Equal(t, []string{"Search"}, headings, "the page has one h1 reading Search")
	assert.True(t, evalJS[bool](s, visiblyHiddenJS+`(document.querySelector('h1'))`), "the h1 is visually hidden but still rendered")
	assert.Equal(t, axNode{Name: "Search"}, s.accessibleNode(`h1`), "the h1 stays exposed to assistive technology")

	assert.Equal(t, "Search documents…", evalJS[string](s, `document.getElementById('searchQuery').getAttribute('placeholder')`))
	assert.Equal(t, "Search documents", s.accessibleNode(`#searchQuery`).Name)

	body := evalJS[string](s, `document.body.innerText`)
	assert.NotContains(t, body, "Content search", "the brand subtitle is removed")
	assert.NotContains(t, body, "Full-text search over every document", "the lede paragraph is removed")
	assert.Equal(t, "Filter by label", s.textOf(`#browseTitle`))
	assert.NotContains(t, body, "Browse by label")
}

func TestBrowser_IdleSearchShowsNoKeyboardHintRow(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()

	assert.Empty(t, s.textOf(`#searchStatus`), "the idle status line is empty")
	assert.Zero(t, evalJS[int](s, `document.querySelectorAll('#searchStatus kbd, #searchNotice kbd').length`),
		"no keyboard hints are rendered under the search box")
}

func TestBrowser_ResultCountWording(t *testing.T) {
	cases := []struct {
		name  string
		query url.Values
		want  string
	}{
		{name: "below the limit", query: url.Values{"q": {"orbit"}}, want: "3 results for orbit"},
		{name: "all matches fill the limit", query: url.Values{"q": {"orbit"}, "limit": {"3"}}, want: "3 results for orbit"},
		{name: "more matches than a limit of one", query: url.Values{"q": {"orbit"}, "limit": {"1"}}, want: "Showing 1 of 3 results for orbit"},
		{name: "single result below the limit", query: url.Values{"q": {"zephyr"}}, want: "1 result for zephyr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.run(chromedp.Navigate(s.searchPageURL(tc.query)))
			s.waitForSearchState("results")

			assert.Equal(t, tc.want, s.textOf(`#searchStatus`))
		})
	}
}

func TestBrowser_ResultCountWordingWithMoreMatchesThanShown(t *testing.T) {
	results := make([]string, 20)
	for i := range results {
		results[i] = fmt.Sprintf(`{"chunk_id":"c%[1]d","source_uri":"acdc://doc%[1]d","chunk_uri":"acdc://doc%[1]d#c%[1]d",`+
			`"title":"Doc %[1]d","path":"doc%[1]d.md","heading_path":["Doc %[1]d"],"labels":[],"start_line":1,"end_line":2,`+
			`"score":0.5,"document_url":"/ui/doc?uri=acdc%%3A%%2F%%2Fdoc%[1]d","snippet":"orbit","content":"orbit","content_html":"<p>orbit</p>"}`, i)
	}
	s := startBrowserSession(t)
	s.openSearchPage()
	s.answerRequests("*/api/v1/search*", 200,
		`{"query":"orbit","labels":[],"limit":20,"total":143,"results":[`+strings.Join(results, ",")+`]}`)
	s.typeQuery("orbit")
	s.waitForResultCount(20)

	assert.Equal(t, "Showing 20 of 143 results for orbit", s.textOf(`#searchStatus`))
}

func TestBrowser_LimitOptionsUseSingularForOne(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.Navigate(s.searchPageURL(url.Values{"limit": {"1"}})))
	s.waitForSearchState("idle")

	options := evalJS[map[string]string](s, `Object.fromEntries(Array.from(document.getElementById('searchLimit').options).map(o => [o.value, o.textContent.trim()]))`)
	require.Contains(t, options, "1")
	assert.Equal(t, "1 result", options["1"])
	for value, text := range options {
		if value != "1" {
			assert.Equal(t, value+" results", text)
		}
	}
}

func TestBrowser_LabelChipRemoveButtonName(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.Navigate(s.searchPageURL(url.Values{"q": {"orbit"}, "label": {"alpha"}})))
	s.waitForSearchState("results")

	assert.Equal(t, "Remove label filter alpha", s.accessibleNode(chipSelector("alpha")+` button.chip-remove`).Name)
}

func TestBrowser_BrowseLabelsNameTheirChunkCount(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	labels := getAPI[struct {
		Labels []apiLabelCount `json:"labels"`
	}](t, s, "/api/v1/labels", url.Values{"limit": {"16"}}).Labels
	require.NotEmpty(t, labels)
	s.waitUntil(fmt.Sprintf(`document.querySelectorAll('#browseLabels button[data-label]').length === %d`, len(labels)))

	sawSingular, sawPlural := false, false
	for _, label := range labels {
		unit := "chunks"
		if label.Count == 1 {
			unit, sawSingular = "chunk", true
		} else {
			sawPlural = true
		}
		button := fmt.Sprintf(`#browseLabels button[data-label=%q]`, label.Name)
		assert.Equal(t, fmt.Sprintf("Filter by label %s (%d %s)", label.Name, label.Count, unit),
			evalJS[string](s, fmt.Sprintf(`document.querySelector(%q).getAttribute('title')`, button)))
		name := s.accessibleNode(button).Name
		assert.Truef(t, strings.HasSuffix(strings.Join(strings.Fields(name), " "), fmt.Sprintf("%d %s", label.Count, unit)),
			"label %q must be named with its count and unit, got %q", label.Name, name)
	}
	require.True(t, sawSingular && sawPlural, "the fixture must cover a label on one chunk and a label on several")
}

func TestBrowser_BrowseLabelsEmptyList(t *testing.T) {
	s := startBrowserSession(t)
	s.answerRequests("*/api/v1/labels*", 200, `{"labels":[]}`)
	s.openSearchPage()

	s.waitUntil(`document.getElementById('browseLabels').textContent.trim() !== ''`)
	assert.Equal(t, "No labels available. You can still search by text.", s.textOf(`#browseLabels`))
}

func TestBrowser_BrowseLabelsLoadFailureRetriesOnlyLabels(t *testing.T) {
	s := startBrowserSession(t)
	recovered := s.failRequestsUntilRecovered("*/api/v1/labels*")
	s.openSearchPage()
	retry := `//div[@id="browseLabels"]//button[normalize-space()="Try again"]`
	s.waitUntil(`document.getElementById('browseLabels').textContent.trim() !== ''`)
	require.True(t, evalJS[bool](s, `document.evaluate('`+retry+`', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue?.checkVisibility() === true`),
		"a failed label load offers a visible Try again button, got %q", s.textOf(`#browseLabels`))
	assert.True(t, strings.HasPrefix(s.textOf(`#browseLabels`), "Couldn’t load labels."), "got %q", s.textOf(`#browseLabels`))

	labels := s.recordRequests("/api/v1/labels")
	searches := s.recordRequests("/api/v1/search")
	configs := s.recordRequests("/api/v1/config")
	s.run(chromedp.Evaluate[chromedp.Void](`window.__sameDocument = true`))
	recovered()

	s.run(chromedp.Click(chromedp.Search(retry)))

	labels.waitForCount(t, 1)
	s.waitUntil(`document.querySelectorAll('#browseLabels button[data-label]').length > 0`)
	assert.True(t, evalJS[bool](s, `window.__sameDocument === true`), "retrying must not reload the page")
	assert.Empty(t, searches.urls(), "retrying labels must not search")
	assert.Empty(t, configs.urls(), "retrying labels must not reload the config")
	assert.Len(t, labels.urls(), 1)
}

func TestBrowser_NoResultsNoticeWording(t *testing.T) {
	const (
		every   = "Results must have every selected label. Remove a filter to include more results."
		single  = "Results must have the selected label."
		none    = "No chunk carries this label."
		quoted  = "Quoted words must appear together in this order. Try removing the quotes."
		removeN = "Remove all label filters"
		remove1 = "Remove the label filter"
	)
	cases := []struct {
		name    string
		query   url.Values
		want    []string
		notWant []string
		button  string
	}{
		{name: "several labels", query: url.Values{"label": {"alpha", "beta"}},
			want: []string{every}, notWant: []string{single, none, quoted}, button: removeN},
		{name: "one label with a query", query: url.Values{"q": {"zephyr"}, "label": {"beta"}},
			want: []string{single}, notWant: []string{every, none, quoted}, button: remove1},
		{name: "one label without a query", query: url.Values{"label": {"nosuchlabel"}},
			want: []string{none}, notWant: []string{every, single, quoted}, button: remove1},
		{name: "quoted phrase", query: url.Values{"q": {`"zephyr orbit"`}},
			want: []string{quoted}, notWant: []string{every, single, none}},
		{name: "unbalanced quote", query: url.Values{"q": {`zzqx "`}},
			notWant: []string{every, single, none, quoted}},
		{name: "phrase that matches nothing", query: url.Values{"q": {`"missing phrase"`}},
			want: []string{quoted}, notWant: []string{every, single, none}},
		{name: "curly-quoted phrase", query: url.Values{"q": {`“missing phrase”`}},
			want: []string{quoted}, notWant: []string{every, single, none}},
		{name: "phrase between mixed quotes", query: url.Values{"q": {`zzzqqq "missing phrase”`}},
			want: []string{quoted}, notWant: []string{every, single, none}},
		{name: "quoted punctuation only", query: url.Values{"q": {`zzzqqq "!!!"`}},
			notWant: []string{every, single, none, quoted}},
		{name: "curly-quoted punctuation only", query: url.Values{"q": {`zzzqqq “!!!”`}},
			notWant: []string{every, single, none, quoted}},
		{name: "unpaired third quote after punctuation", query: url.Values{"q": {`zzzqqq "!!!" "zzqx`}},
			notWant: []string{every, single, none, quoted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.run(chromedp.Navigate(s.searchPageURL(tc.query)))
			s.waitForSearchState("no-results")

			notice := s.textOf(`#searchNotice`)
			assert.True(t, strings.HasPrefix(notice, "Try a broader search"), "notice title, got %q", notice)
			assert.NotContains(t, notice, "Nothing matched")
			for _, want := range tc.want {
				assert.Contains(t, notice, want)
			}
			for _, notWant := range tc.notWant {
				assert.NotContains(t, notice, notWant)
			}
			buttons := evalJS[[]string](s, `Array.from(document.querySelectorAll('#searchNotice button')).map(b => b.textContent.trim())`)
			if tc.button == "" {
				assert.Empty(t, buttons)
			} else {
				assert.Equal(t, []string{tc.button}, buttons)
			}
		})
	}
}

// browserClockJS formats the current time as the page formats the failure
// time, so the expectation follows the browser's locale, digits and clock.
const browserClockJS = `new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })`

func TestBrowser_SearchErrorWording(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "unreachable", status: 0, want: "The server could not be reached. Check that it is still running."},
		{name: "server detail shown as is", status: 500, body: `{"error":"index unavailable"}`, want: "index unavailable"},
		{name: "unauthenticated", status: 401, body: `{"error":"unauthorized"}`, want: "Authentication required (401). Check your credentials."},
		{name: "forbidden", status: 403, body: `{"error":"forbidden"}`,
			want: "Access denied (403). Check the server address and your access permissions."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.openSearchPage()
			s.answerRequests("*/api/v1/search*", tc.status, tc.body)

			before := evalJS[string](s, browserClockJS)
			s.typeQuery("orbit")
			s.waitForSearchState("error")
			after := evalJS[string](s, browserClockJS)

			assert.Empty(t, s.textOf(`#searchStatus`), "the status line above the alert is empty")
			lines := evalJS[[]string](s, `(document.querySelector('[role="alert"]')?.innerText ?? '')
				.split('\n').map(l => l.trim()).filter(Boolean)`)
			require.NotEmpty(t, lines, "an alert must describe the failure")
			assert.Contains(t, []string{"Search failed · " + before, "Search failed · " + after}, lines[0],
				"the alert title carries the time, formatted by the browser's locale")
			assert.Contains(t, lines, tc.want)
			assert.Equal(t, 1, strings.Count(evalJS[string](s, `document.body.innerText`), "Search failed"))
			assert.NotContains(t, evalJS[string](s, `document.body.innerText`), "The server answered:")
		})
	}
}

func TestBrowser_ResultCardPreviewToggleAndOpenLink(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.typeQuery("orbit")
	s.waitForResultCount(3)
	expected := apiSearch(t, s, url.Values{"q": {"orbit"}})
	require.Len(t, expected, 3)

	for _, result := range expected {
		article := resultSelector(result.ChunkID)
		link := s.requireOpenDocumentLink(result.ChunkID)
		href := evalJS[string](s, fmt.Sprintf(`document.evaluate(%q, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue.getAttribute('href')`, link))
		assert.Equal(t, result.DocumentURL, href, "the card links to its section")
		assert.True(t, evalJS[bool](s, fmt.Sprintf(`(() => {
			const a = document.querySelector(%q);
			const link = document.evaluate(%q, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue;
			const r = link.getBoundingClientRect();
			const others = Array.from(a.querySelectorAll('*'))
				.filter(e => e.children.length === 0 && !link.contains(e) && e.checkVisibility())
				.map(e => e.getBoundingClientRect())
				.filter(o => o.width > 1 && o.height > 1);
			return r.right >= Math.max(...others.map(o => o.right)) - 2 && r.bottom >= Math.max(...others.map(o => o.bottom)) - 2;
		})()`, article, link)), "the Open document link sits at the bottom right of the card")

		header := article + ` button.result-header`
		s.requireToggleWithoutText(article, header)
		title := s.textOf(article + ` .result-title`)
		require.NotEmpty(t, title)
		name := s.accessibleNode(header).Name
		assert.Truef(t, strings.HasPrefix(name, title), "header name %q must stay title based", name)
		assert.NotContains(t, name, "preview")
	}

	article := resultSelector(expected[0].ChunkID)
	header := article + ` button.result-header`
	s.run(chromedp.Click(chromedp.CSS(header)))
	s.run(chromedp.WaitReady(chromedp.CSS(header + `[aria-expanded="true"]`)))
	s.requireToggleWithoutText(article, header)
	assert.NotContains(t, s.accessibleNode(header).Name, "preview")

	s.run(chromedp.Click(chromedp.CSS(header)))
	s.run(chromedp.WaitReady(chromedp.CSS(header + `[aria-expanded="false"]`)))
	s.requireToggleWithoutText(article, header)
}

// requireToggleWithoutText asserts that the card names no preview action in
// visible text and that the header still shows its chevron.
func (s *browserSession) requireToggleWithoutText(article, header string) {
	s.t.Helper()
	texts := evalJS[[]string](s, fmt.Sprintf(`Array.from(document.querySelector(%q).querySelectorAll('*'))
		.filter(e => e.checkVisibility({opacityProperty: true, visibilityProperty: true}))
		.filter(e => /\b(show|hide) preview\b/i.test(e.textContent))
		.map(e => e.textContent.trim())`, article))
	assert.Empty(s.t, texts, "the card shows no Show preview or Hide preview text")
	assert.True(s.t, evalJS[bool](s, fmt.Sprintf(`Array.from(document.querySelector(%q).querySelectorAll('svg'))
		.some(svg => svg.checkVisibility() && svg.getBoundingClientRect().width > 1)`, header)),
		"the header keeps its chevron")
}

func TestBrowser_PreviewBarShowsOnlyLineRangeAndPath(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.typeQuery("zephyr")
	s.waitForResultCount(1)
	result := apiSearch(t, s, url.Values{"q": {"zephyr"}})[0]
	article := resultSelector(result.ChunkID)

	s.run(chromedp.Click(chromedp.CSS(article + ` button.result-header`)))
	s.run(chromedp.WaitVisible(chromedp.CSS(article + ` .result-preview .preview-bar`)))

	want := fmt.Sprintf("Lines %d–%d of %s", result.StartLine, result.EndLine, result.Path)
	if result.StartLine == result.EndLine {
		want = fmt.Sprintf("Line %d of %s", result.StartLine, result.Path)
	}
	assert.Equal(t, want, s.textOf(article+` .result-preview .preview-bar`))
	assert.Zero(t, evalJS[int](s, fmt.Sprintf(`document.querySelectorAll(%q).length`, article+` .result-preview .preview-bar :is(a, button)`)),
		"the preview bar has no links or buttons")
	assert.Equal(t, 1, evalJS[int](s, fmt.Sprintf(`Array.from(document.querySelectorAll(%q)).filter(a => a.textContent.trim() === 'Open document').length`, article+` a`)),
		"the card has exactly one Open document link while expanded")
}

func TestBrowser_PreviewBarUsesSingularLineForOneLineChunk(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.answerRequests("*/api/v1/search*", 200, `{"query":"zephyr","labels":[],"limit":20,"total":1,"results":[{
		"chunk_id":"c1","source_uri":"acdc://alpha/handbook","chunk_uri":"acdc://alpha/handbook#c1","title":"Handbook",
		"path":"alpha/handbook.md","heading_path":["Handbook"],"labels":["alpha"],"start_line":12,"end_line":12,"score":0.5,
		"document_url":"/ui/doc?uri=acdc%3A%2F%2Falpha%2Fhandbook","snippet":"zephyr","content":"zephyr","content_html":"<p>zephyr</p>"}]}`)
	s.typeQuery("zephyr")
	s.waitForResultCount(1)
	article := resultSelector("c1")

	s.run(chromedp.Click(chromedp.CSS(article + ` button.result-header`)))
	s.run(chromedp.WaitVisible(chromedp.CSS(article + ` .result-preview .preview-bar`)))

	assert.Equal(t, "Line 12 of alpha/handbook.md", s.textOf(article+` .result-preview .preview-bar`))
}

func TestBrowser_ScoreTooltipWording(t *testing.T) {
	s := startBrowserSession(t)
	s.openSearchPage()
	s.typeQuery("orbit")
	s.waitForResultCount(3)

	titles := evalJS[[]string](s, resultArticlesJS+`.map(a => a.querySelector('.result-score')?.getAttribute('title') ?? '')`)
	pattern := regexp.MustCompile(`^Score (\d+\.\d{2}|<0\.01) \((\d{1,3})% of the highest score in this search\)$`)
	sawTop := false
	for _, title := range titles {
		m := pattern.FindStringSubmatch(title)
		if assert.NotNilf(t, m, "score tooltip %q", title) {
			sawTop = sawTop || m[2] == "100"
		}
	}
	assert.True(t, sawTop, "the highest-scoring result reads 100%")
}
