package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// anchorFeedbackGoneDeadline bounds how long "transient" copy feedback may stay.
const anchorFeedbackGoneDeadline = 10 * time.Second

func TestBrowser_DocumentPageBackLinkAndLabelWording(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
	s.waitForDocumentState("ready")

	assert.Equal(t, "Back to search", s.textOf(`#backToSearch`))
	titles := evalJS[map[string]string](s, `Object.fromEntries(Array.from(document.querySelectorAll('#docLabels a[data-label]')).map(a => [a.dataset.label, a.getAttribute('title')]))`)
	require.NotEmpty(t, titles)
	for label, title := range titles {
		assert.Equal(t, "Show results with label "+label, title)
	}
}

func TestBrowser_DocumentNotFoundWording(t *testing.T) {
	cases := []struct {
		name       string
		uri        string
		wantButton string
		wantHref   string
	}{
		{name: "term derived from the URI", uri: "acdc://does/not/exist", wantButton: "Search for “exist”", wantHref: "/ui/?q=exist"},
		{name: "no term in the URI", uri: "acdc://", wantButton: "Go to search", wantHref: "/ui/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.run(chromedp.Navigate(s.documentPageURL(tc.uri, "")))
			s.waitForDocumentState("not-found")

			assert.Equal(t, []string{"Document not found"}, s.visibleTextsOf(`#docStatus h1`))
			assert.NotContains(t, evalJS[string](s, `document.body.innerText`), "The server itself is working.")
			assert.Equal(t, tc.uri, s.textOf(`#docMissingUri`))
			assert.Equal(t, tc.wantButton, s.textOf(`#docSearchLink`))
			assert.Equal(t, tc.wantHref, evalJS[string](s, `document.getElementById('docSearchLink').getAttribute('href')`))
		})
	}
}

func TestBrowser_DocumentMissingURIWording(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.Navigate(s.baseURL + "/ui/doc"))
	s.waitForDocumentState("missing-uri")

	assert.Equal(t, []string{"No document specified"}, s.visibleTextsOf(`#docStatus h1`))
	assert.Contains(t, s.visibleTextsOf(`#docStatus p`), "This link doesn’t specify a document.")
}

func TestBrowser_DocumentLoadErrorWording(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "unreachable", status: 0, want: "The server could not be reached. Check that it is still running, then try again."},
		{name: "server detail shown as is", status: 500, body: `{"error":"index unavailable"}`, want: "index unavailable"},
		{name: "unauthenticated", status: 401, body: `{"error":"unauthorized"}`, want: "Authentication required (401). Check your credentials."},
		{name: "forbidden", status: 403, body: `{"error":"forbidden"}`,
			want: "Access denied (403). Check the server address and your access permissions."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.answerRequests("*/api/v1/document*", tc.status, tc.body)

			s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
			s.waitForDocumentState("error")

			assert.Equal(t, []string{"Couldn’t load the document"}, s.visibleTextsOf(`#docStatus h1`))
			assert.Equal(t, tc.want, s.textOf(`#docErrorMessage`))
		})
	}
}

func TestBrowser_DocumentLoadingIsAnnounced(t *testing.T) {
	s := startBrowserSession(t)
	release := s.holdRequests("*/api/v1/document*")
	t.Cleanup(release)

	s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
	s.waitForDocumentState("loading")

	assert.True(t, evalJS[bool](s, `Array.from(document.querySelectorAll('#docStatus *'))
		.some(e => e.textContent.trim() === 'Loading document…' && e.closest('[aria-hidden="true"]') === null
			&& e.closest('[aria-live], [role="status"]') !== null)`),
		"the loading state exposes Loading document… inside a live region")
	assert.True(t, evalJS[bool](s, `(() => {
		const lines = Array.from(document.querySelectorAll('#docStatus .skeleton-line'));
		return lines.length > 0 && lines.every(e => e.closest('[aria-hidden="true"]') !== null);
	})()`), "the skeleton stays hidden from assistive technology")

	release()
	s.waitForDocumentState("ready")
}

func TestBrowser_HeadingAnchorsAreNamedAsCopyActions(t *testing.T) {
	s := startBrowserSession(t)
	s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
	s.waitForDocumentState("ready")

	type anchor struct {
		Heading string `json:"heading"`
		Label   string `json:"label"`
		Title   string `json:"title"`
	}
	anchors := evalJS[[]anchor](s, `Array.from(document.querySelectorAll('#docContent a.heading-anchor')).map(a => {
		const heading = a.closest('h1, h2, h3, h4, h5, h6').cloneNode(true);
		heading.querySelectorAll('a.heading-anchor').forEach(n => n.remove());
		return {heading: heading.textContent.trim(), label: a.getAttribute('aria-label'), title: a.getAttribute('title')};
	})`)
	require.NotEmpty(t, anchors)
	for _, a := range anchors {
		assert.Equal(t, "Copy link to section "+a.Heading, a.Label)
		assert.Equal(t, "Copy link to section "+a.Heading, a.Title)
	}
}

func TestBrowser_HeadingAnchorClickGivesCopyFeedback(t *testing.T) {
	cases := []struct {
		name      string
		clipboard string
		want      string
	}{
		{name: "clipboard available", want: "Section link copied",
			clipboard: `{writeText: async (text) => { window.__copied = text; }}`},
		{name: "clipboard unavailable", want: "Copy the section link from the address bar",
			clipboard: `undefined`},
	}
	const heading = "zephyr-calibration"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
			s.waitForDocumentState("ready")
			s.run(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(
				`Object.defineProperty(navigator, 'clipboard', {configurable: true, value: %s})`, tc.clipboard)))
			anchor := fmt.Sprintf(`#%s a.heading-anchor`, heading)
			href := evalJS[string](s, fmt.Sprintf(`document.querySelector(%q).href`, anchor))
			require.Contains(t, href, "#"+heading, "the anchor keeps a real fragment link")

			s.run(chromedp.Click(chromedp.CSS(anchor)))

			feedbackJS := fmt.Sprintf(`(() => {
				const h = document.getElementById(%q).getBoundingClientRect();
				return Array.from(document.body.querySelectorAll('*')).some(e => {
					if (e.children.length > 0 || e.textContent.trim() !== %q) return false;
					if (!e.checkVisibility({opacityProperty: true, visibilityProperty: true})) return false;
					const r = e.getBoundingClientRect();
					return r.width > 1 && r.height > 1 && r.top < h.bottom && r.bottom > h.top;
				});
			})()`, heading, tc.want)
			s.waitUntilWithin(requestCountDeadline, feedbackJS)
			s.waitUntilWithin(requestCountDeadline, fmt.Sprintf(`Array.from(document.querySelectorAll('[aria-live], [role="status"]')).some(e => e.textContent.trim() === %q)`, tc.want))
			assert.Equal(t, heading, s.location().Fragment, "following the anchor still sets the fragment")
			if tc.clipboard != "undefined" {
				assert.Equal(t, href, evalJS[string](s, `window.__copied`))
			}

			s.waitUntilWithin(anchorFeedbackGoneDeadline, "!"+feedbackJS)
		})
	}
}
