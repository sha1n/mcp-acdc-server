package integration

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowser_NarrowViewportKeepsOpenDocumentLinkVisible(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.EmulateViewport(320, 640))
	labels := []string{
		"an-exceptionally-long-label-name-that-does-not-fit-on-one-line",
		"another-quite-long-label-name",
		"third-long-label-for-wrapping",
	}
	quoted := `"` + strings.Join(labels, `","`) + `"`
	s.answerRequests("*/api/v1/search*", 200, fmt.Sprintf(`{"query":"zephyr","labels":[],"limit":20,"total":1,"results":[{
		"chunk_id":"c1","source_uri":"acdc://alpha/handbook","chunk_uri":"acdc://alpha/handbook#c1","title":"Handbook",
		"path":"alpha/handbook.md","heading_path":["Handbook"],"labels":[%s],"start_line":1,"end_line":3,"score":0.5,
		"document_url":"/ui/doc?uri=acdc%%3A%%2F%%2Falpha%%2Fhandbook","snippet":"zephyr","content":"zephyr","content_html":"<p>zephyr</p>"}]}`, quoted))
	s.openSearchPage()
	s.typeQuery("zephyr")
	s.waitForResultCount(1)
	link := s.requireOpenDocumentLink("c1")

	geometry := evalJS[map[string]float64](s, fmt.Sprintf(`(() => {
		const article = document.querySelector(%q);
		const link = document.evaluate(%q, document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue;
		const foot = link.parentElement;
		const l = link.getBoundingClientRect(), a = article.getBoundingClientRect();
		return {
			viewport: document.documentElement.clientWidth,
			linkLeft: l.left, linkRight: l.right,
			cardLeft: a.left, cardRight: a.right,
			footOverflow: foot.scrollWidth - foot.clientWidth,
			pageOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
		};
	})()`, resultSelector("c1"), link))
	assert.LessOrEqual(t, geometry["viewport"], 320.0, "the viewport is emulated at 320px")
	assert.GreaterOrEqual(t, geometry["linkLeft"], 0.0, "the link starts inside the viewport: %v", geometry)
	assert.LessOrEqual(t, geometry["linkRight"], geometry["viewport"], "the link ends inside the viewport: %v", geometry)
	assert.GreaterOrEqual(t, geometry["linkLeft"], geometry["cardLeft"], "the link starts inside the card: %v", geometry)
	assert.LessOrEqual(t, geometry["linkRight"], geometry["cardRight"], "the link ends inside the card: %v", geometry)
	assert.LessOrEqual(t, geometry["footOverflow"], 0.0, "the card footer wraps instead of overflowing: %v", geometry)
	assert.LessOrEqual(t, geometry["pageOverflow"], 0.0, "the page does not scroll sideways: %v", geometry)
}

// labelsRetryHarness fails the first labels request and holds every later one
// until settle answers it, so a test can act while a retry is pending.
type labelsRetryHarness struct {
	mu       sync.Mutex
	held     []*fetch.EventRequestPaused
	attempts atomic.Int32
}

func TestBrowser_BrowseLabelsRetryIsSingleFlight(t *testing.T) {
	s := startBrowserSession(t)
	h := &labelsRetryHarness{}
	s.interceptRequests("*/api/v1/labels*", func(paused *fetch.EventRequestPaused) {
		if h.attempts.Add(1) == 1 {
			_, _ = chromedp.Call(s.ctx, fetch.FailRequest, fetch.FailRequestParams{
				RequestID: paused.RequestID, ErrorReason: network.ErrorReasonConnectionRefused,
			})
			return
		}
		h.mu.Lock()
		h.held = append(h.held, paused)
		h.mu.Unlock()
	})
	settle := func(fail bool) {
		h.mu.Lock()
		held := h.held
		h.held = nil
		h.mu.Unlock()
		for _, paused := range held {
			if fail {
				_, _ = chromedp.Call(s.ctx, fetch.FailRequest, fetch.FailRequestParams{
					RequestID: paused.RequestID, ErrorReason: network.ErrorReasonConnectionRefused,
				})
			} else {
				_, _ = chromedp.Call(s.ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: paused.RequestID})
			}
		}

	}
	s.openSearchPage()
	retry := `//div[@id="browseLabels"]//button[normalize-space()="Try again"]`
	s.waitUntil(`document.getElementById('browseLabels').textContent.trim() !== ''`)
	require.True(t, evalJS[bool](s, `document.evaluate('`+retry+`', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue?.checkVisibility() === true`),
		"a failed label load offers a visible Try again button, got %q", s.textOf(`#browseLabels`))
	labels := s.recordRequests("/api/v1/labels")

	// Two activations in one task: the second lands before any response.
	s.run(chromedp.Evaluate[chromedp.Void](`(() => {
		const button = document.evaluate('` + retry + `', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue;
		button.click();
		button.click();
	})()`))
	labels.waitForCount(t, 1)
	pending := evalJS[map[string]any](s, `(() => {
		const button = document.evaluate('`+retry+`', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue;
		return { present: button !== null, disabled: button?.disabled === true || button?.getAttribute('aria-disabled') === 'true' };
	})()`)
	if pending["present"] == true {
		assert.Equal(t, true, pending["disabled"], "the Try again button is inert while its request is pending")
	}

	// A third activation while the request is still pending.
	s.run(chromedp.Evaluate[chromedp.Void](`document.evaluate('` + retry + `', document, null, XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue?.click()`))
	assert.Never(t, func() bool { return len(labels.urls()) > 1 }, requestCountDeadline/4, 25*time.Millisecond,
		"activating Try again repeatedly issues exactly one labels request")

	settle(false)
	s.waitUntil(`document.querySelectorAll('#browseLabels button[data-label]').length > 0`)
	recovered := evalJS[int](s, `document.querySelectorAll('#browseLabels button[data-label]').length`)

	// Any extra request the page did issue now fails late; it must not
	// overwrite the recovered list.
	settle(true)
	assert.Never(t, func() bool {
		return evalJS[int](s, `document.querySelectorAll('#browseLabels button[data-label]').length`) != recovered
	}, requestCountDeadline/4, 25*time.Millisecond, "a late failure must not overwrite the recovered labels")
	assert.NotContains(t, s.textOf(`#browseLabels`), "Couldn’t load labels.")
	assert.Len(t, labels.urls(), 1, "exactly one labels request follows the double activation")
}
