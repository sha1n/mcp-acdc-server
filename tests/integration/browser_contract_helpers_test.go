package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// axNode is the accessibility-tree view of one element, as assistive technology sees it.
type axNode struct {
	Name    string
	Ignored bool
}

// accessibleNode reads the computed accessible name of the first element matching
// selector from Chrome's accessibility tree, so the assertion covers labels,
// aria-label, aria-labelledby and aria-hidden content the way a screen reader does.
func (s *browserSession) accessibleNode(selector string) axNode {
	s.t.Helper()
	found, err := chromedp.Call(s.ctx, runtime.Evaluate, runtime.EvaluateParams{
		Expression: fmt.Sprintf(`document.querySelector(%q)`, selector),
	})
	require.NoError(s.t, err)
	require.NotNil(s.t, found.Result, "no result evaluating %s", selector)
	require.NotEmptyf(s.t, found.Result.ObjectID, "no element matches %s", selector)
	fetchRelatives := false
	tree, err := chromedp.Call(s.ctx, accessibility.GetPartialAXTree, accessibility.GetPartialAXTreeParams{
		ObjectID:       found.Result.ObjectID,
		FetchRelatives: &fetchRelatives,
	})
	require.NoError(s.t, err)
	require.NotEmptyf(s.t, tree.Nodes, "no accessibility node for %s", selector)
	node := tree.Nodes[0]
	out := axNode{Ignored: node.Ignored}
	if node.Name != nil && len(node.Name.Value) > 0 {
		require.NoError(s.t, json.Unmarshal(node.Name.Value, &out.Name))
	}
	return out
}

// textOf returns the whitespace-normalised textContent of the first element matching selector.
func (s *browserSession) textOf(selector string) string {
	s.t.Helper()
	return evalJS[string](s, fmt.Sprintf(`(document.querySelector(%q)?.textContent ?? '').replace(/\s+/g, ' ').trim()`, selector))
}

// visibleTextsOf returns the normalised text of every rendered element matching selector.
func (s *browserSession) visibleTextsOf(selector string) []string {
	s.t.Helper()
	return evalJS[[]string](s, fmt.Sprintf(`Array.from(document.querySelectorAll(%q))
		.filter(e => e.checkVisibility({opacityProperty: true, visibilityProperty: true}))
		.map(e => e.textContent.replace(/\s+/g, ' ').trim())`, selector))
}

// visiblyHiddenJS reports whether el is exposed but painted into at most a 1px
// clipped box, the "visually hidden" pattern, rather than not rendered at all.
const visiblyHiddenJS = `(el => {
	if (!el || !el.checkVisibility()) return false;
	for (let a = el; a && a !== document.body; a = a.parentElement) {
		const r = a.getBoundingClientRect(), cs = getComputedStyle(a);
		const clips = cs.overflow !== 'visible' || cs.clip !== 'auto' || cs.clipPath !== 'none';
		if ((r.width <= 1 || r.height <= 1) && clips) return true;
	}
	return false;
})`

// interceptRequests pauses every request matching urlPattern and hands it to
// respond, which must settle it. Only one interception may be active per session
// because fetch.Enable replaces the previous patterns.
func (s *browserSession) interceptRequests(urlPattern string, respond func(*fetch.EventRequestPaused)) {
	s.t.Helper()
	require.NoError(s.t, chromedp.Listen(s.ctx, func(ev any) {
		if paused, ok := ev.(*fetch.EventRequestPaused); ok {
			go respond(paused)
		}
	}))
	_, err := chromedp.Call(s.ctx, fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: urlPattern}}})
	require.NoError(s.t, err)
}

// answerRequests answers matching requests with status and a JSON body instead of
// reaching the server. Status 0 fails them as a refused connection.
func (s *browserSession) answerRequests(urlPattern string, status int, body string) {
	s.t.Helper()
	s.interceptRequests(urlPattern, func(paused *fetch.EventRequestPaused) {
		if status == 0 {
			_, _ = chromedp.Call(s.ctx, fetch.FailRequest, fetch.FailRequestParams{
				RequestID: paused.RequestID, ErrorReason: network.ErrorReasonConnectionRefused,
			})
			return
		}
		_, _ = chromedp.Call(s.ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
			RequestID:       paused.RequestID,
			ResponseCode:    int64(status),
			ResponseHeaders: []*fetch.HeaderEntry{{Name: "Content-Type", Value: "application/json"}},
			Body:            []byte(body),
		})
	})
}

// failRequestsUntilRecovered fails matching requests as refused connections until
// the returned recover function is called; later requests reach the server.
func (s *browserSession) failRequestsUntilRecovered(urlPattern string) (recovered func()) {
	s.t.Helper()
	var done atomic.Bool
	s.interceptRequests(urlPattern, func(paused *fetch.EventRequestPaused) {
		if done.Load() {
			_, _ = chromedp.Call(s.ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: paused.RequestID})
			return
		}
		_, _ = chromedp.Call(s.ctx, fetch.FailRequest, fetch.FailRequestParams{
			RequestID: paused.RequestID, ErrorReason: network.ErrorReasonConnectionRefused,
		})
	})
	return func() { done.Store(true) }
}

type apiSearchResult struct {
	ChunkID     string  `json:"chunk_id"`
	Title       string  `json:"title"`
	Path        string  `json:"path"`
	StartLine   int     `json:"start_line"`
	EndLine     int     `json:"end_line"`
	Score       float64 `json:"score"`
	DocumentURL string  `json:"document_url"`
}

type apiLabelCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// getAPI decodes a JSON API response straight from the server, outside the
// browser, so expectations come from the contract's data source and not the DOM.
func getAPI[T any](t *testing.T, s *browserSession, path string, query url.Values) T {
	t.Helper()
	resp, err := http.Get(s.baseURL + path + "?" + query.Encode())
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s", path)
	var out T
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func apiSearch(t *testing.T, s *browserSession, query url.Values) []apiSearchResult {
	t.Helper()
	return getAPI[struct {
		Results []apiSearchResult `json:"results"`
	}](t, s, "/api/v1/search", query).Results
}

// requireOpenDocumentLink fails at once when a rendered result card lacks its
// "Open document" link, instead of waiting out the browser timeout, and returns
// the link's XPath.
func (s *browserSession) requireOpenDocumentLink(chunkID string) string {
	s.t.Helper()
	xpath := openDocumentLinkXPath(chunkID)
	require.Truef(s.t, evalJS[bool](s, fmt.Sprintf(`document.evaluate(%q, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue !== null`, xpath)),
		"result %s has no Open document link outside its expander and preview", chunkID)
	s.waitUntil(fmt.Sprintf(`document.evaluate(%q, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue?.checkVisibility() === true`, xpath))
	return xpath
}

// openDocumentLinkXPath matches a result card's "Open document" link that sits
// outside both the expander button and the expanded preview region.
func openDocumentLinkXPath(chunkID string) string {
	return fmt.Sprintf(`//article[@data-chunk-id=%q]//a[normalize-space()="Open document" and not(ancestor::button) and not(ancestor::*[@role="region"][ancestor::article])]`, chunkID)
}
