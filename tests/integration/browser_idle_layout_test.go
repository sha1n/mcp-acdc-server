package integration

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type layoutRect struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

func (r layoutRect) centreY() float64 { return (r.Top + r.Bottom) / 2 }

type searchLayout struct {
	ViewportHeight float64    `json:"viewportHeight"`
	Topbar         layoutRect `json:"topbar"`
	SearchBox      layoutRect `json:"searchBox"`
	SearchBar      layoutRect `json:"searchBar"`
	BrowseTitle    layoutRect `json:"browseTitle"`
	FirstLabel     layoutRect `json:"firstLabel"`
}

func (s *browserSession) searchLayout() searchLayout {
	s.t.Helper()
	return evalJS[searchLayout](s, `(() => {
		const rect = el => {
			const r = el.getBoundingClientRect();
			return {top: r.top, bottom: r.bottom, left: r.left, right: r.right};
		};
		return {
			viewportHeight: window.innerHeight,
			topbar: rect(document.querySelector('header.topbar')),
			searchBox: rect(document.getElementById('searchBox')),
			searchBar: rect(document.querySelector('.search-bar')),
			browseTitle: rect(document.getElementById('browseTitle')),
			firstLabel: rect(document.querySelector('#browseLabels button[data-label]')),
		};
	})()`)
}

func (s *browserSession) openIdleSearchPage(width, height int64) searchLayout {
	s.t.Helper()
	s.run(chromedp.EmulateViewport(width, height))
	s.openSearchPage()
	s.waitUntil(`document.querySelectorAll('#browseLabels button[data-label]').length > 0`)
	require.Zero(s.t, evalJS[int](s, resultArticlesJS+`.length`), "the idle page shows no results")
	return s.searchLayout()
}

// requireStackedWithoutOverlap asserts the top bar, search box, status bar
// (when rendered) and label list follow each other top to bottom and the search box is
// fully inside the viewport.
func requireStackedWithoutOverlap(t *testing.T, l searchLayout) {
	t.Helper()
	assert.GreaterOrEqual(t, l.SearchBox.Top, l.Topbar.Bottom, "the search box sits below the top bar")
	formBottom := l.SearchBox.Bottom
	if l.SearchBar.Bottom > l.SearchBar.Top {
		assert.GreaterOrEqual(t, l.SearchBar.Top, l.SearchBox.Bottom, "the status bar sits below the search box")
		formBottom = l.SearchBar.Bottom
	}
	assert.GreaterOrEqual(t, l.BrowseTitle.Top, formBottom, "Filter by label sits below the search form")
	assert.GreaterOrEqual(t, l.SearchBox.Top, 0.0, "the search box top is visible")
	assert.LessOrEqual(t, l.SearchBox.Bottom, l.ViewportHeight, "the search box bottom is visible")
}

func TestBrowser_IdleSearchBoxSitsTowardsTheVerticalCentre(t *testing.T) {
	s := startBrowserSession(t)
	l := s.openIdleSearchPage(1280, 800)

	requireStackedWithoutOverlap(t, l)
	centre := l.SearchBox.centreY() / l.ViewportHeight
	assert.GreaterOrEqualf(t, centre, 0.35, "the idle search box centre lies at %.0f%% of the viewport height, expected at least 35%%", centre*100)
	assert.Lessf(t, centre, 0.60, "the idle search box centre lies at %.0f%% of the viewport height, expected below 60%%", centre*100)
	assert.LessOrEqual(t, l.BrowseTitle.Bottom, l.ViewportHeight, "Filter by label stays visible")
	assert.Less(t, l.FirstLabel.Top, l.ViewportHeight, "the label list starts inside the viewport")
}

func TestBrowser_SearchBoxMovesToTheTopOnceResultsShow(t *testing.T) {
	s := startBrowserSession(t)
	s.openIdleSearchPage(1280, 800)

	s.typeQuery("orbit")
	s.waitForResultCount(3)

	l := s.searchLayout()
	assert.GreaterOrEqual(t, l.SearchBox.Top, l.Topbar.Bottom, "the search box sits below the top bar")
	assert.LessOrEqualf(t, l.SearchBox.Top/l.ViewportHeight, 0.20, "with results the search box top lies at %.0f%% of the viewport height", l.SearchBox.Top/l.ViewportHeight*100)
}

func TestBrowser_IdleSearchLayoutFitsAShortViewport(t *testing.T) {
	s := startBrowserSession(t)
	l := s.openIdleSearchPage(320, 568)

	requireStackedWithoutOverlap(t, l)
	assert.LessOrEqual(t, l.SearchBox.Right, 320.0, "the search box fits the viewport width")
	assert.GreaterOrEqual(t, l.SearchBox.Left, 0.0, "the search box fits the viewport width")
}
