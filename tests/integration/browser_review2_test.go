package integration

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowser_ReplacedTokenCannotAcceptStaleSuggestion(t *testing.T) {
	cases := []struct {
		name      string
		selectKey string
		acceptKey string
	}{
		{name: "Tab", acceptKey: kb.Tab},
		{name: "Enter on highlighted option", selectKey: kb.ArrowDown, acceptKey: kb.Enter},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.openSearchPage()
			labels := s.recordRequests("/api/v1/labels")
			s.delayRequests("*/api/v1/labels*", lateLabelsDelay)
			s.run(chromedp.Focus(chromedp.CSS(`#searchQuery`)))

			s.run(chromedp.KeyEvent("alp"))
			s.run(chromedp.WaitVisible(chromedp.CSS(suggestionSelector("alpha"))))
			if tc.selectKey != "" {
				s.run(chromedp.KeyEvent(tc.selectKey))
			}

			s.run(chromedp.Evaluate[chromedp.Void](`document.getElementById('searchQuery').select()`))
			s.run(chromedp.KeyEvent("gam"))
			waitForLabelsRequestFor(t, labels, "gam")

			s.run(chromedp.KeyEvent(tc.acceptKey))

			assert.Empty(t, s.chipLabels(), "a suggestion listed for the replaced token must not be accepted")
			assert.Equal(t, "gam", s.inputValue())
		})
	}
}

func waitForLabelsRequestFor(t *testing.T, labels *requestRecorder, token string) {
	t.Helper()
	require.Eventuallyf(t, func() bool {
		for _, u := range labels.urls() {
			if u.Query().Get("q") == token {
				return true
			}
		}
		return false
	}, requestCountDeadline, 10*time.Millisecond, "expected a labels request for %q", token)
}
