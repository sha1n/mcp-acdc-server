package integration

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// topbarControl is the measured geometry of one link or button in the top bar.
type topbarControl struct {
	Name string `json:"name"`
	// Box is the control's border box; Bar is the top bar's content box.
	Left, Right, Top, Bottom float64
	// Lines is the largest number of line boxes any rendered text node inside the control occupies.
	Lines int
	// ScrollOverflow is scrollWidth - clientWidth: positive when content is clipped.
	ScrollOverflow float64
	// Width is the rendered width; Unshrunk is its width with flex shrinking turned off.
	Width, Unshrunk float64
}

type topbarGeometry struct {
	Viewport      float64         `json:"viewport"`
	BarLeft       float64         `json:"barLeft"`
	BarRight      float64         `json:"barRight"`
	BarTop        float64         `json:"barTop"`
	BarBottom     float64         `json:"barBottom"`
	BarOverflow   float64         `json:"barOverflow"`
	PageOverflow  float64         `json:"pageOverflow"`
	Controls      []topbarControl `json:"controls"`
	ControlsFound []string        `json:"controlsFound"`
}

// topbarGeometryJS measures every rendered link and button in the top bar.
// Unshrunk is read by setting flex: none on the control for one synchronous
// layout and restoring its inline style, so it is the width the control asks
// for (declared size or max-content); a smaller rendered width means flexbox
// squeezed it below what its content and styles need.
const topbarGeometryJS = `(() => {
	const inner = document.querySelector('.topbar-inner');
	const b = inner.getBoundingClientRect(), cs = getComputedStyle(inner);
	const bar = {
		left: b.left + parseFloat(cs.paddingLeft) - 0.5,
		right: b.right - parseFloat(cs.paddingRight) + 0.5,
		top: b.top + parseFloat(cs.paddingTop) - 0.5,
		bottom: b.bottom - parseFloat(cs.paddingBottom) + 0.5,
	};
	const linesOf = el => {
		let most = 0;
		const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
		for (let n = walker.nextNode(); n; n = walker.nextNode()) {
			if (!n.textContent.trim() || !n.parentElement.checkVisibility()) continue;
			const range = document.createRange();
			range.selectNodeContents(n);
			const tops = new Set(Array.from(range.getClientRects()).filter(r => r.width > 0).map(r => Math.round(r.top)));
			most = Math.max(most, tops.size);
		}
		return most;
	};
	const controls = Array.from(inner.querySelectorAll(':scope > :is(a, button)'))
		.filter(el => el.checkVisibility())
		.map(el => {
			const r = el.getBoundingClientRect();
			const saved = el.getAttribute('style');
			el.style.flex = 'none';
			const unshrunk = el.getBoundingClientRect().width;
			if (saved === null) el.removeAttribute('style'); else el.setAttribute('style', saved);
			return {
				name: el.id || el.classList[0], Left: r.left, Right: r.right, Top: r.top, Bottom: r.bottom,
				Lines: linesOf(el), ScrollOverflow: el.scrollWidth - el.clientWidth,
				Width: r.width, Unshrunk: unshrunk,
			};
		});
	return {
		viewport: document.documentElement.clientWidth,
		barLeft: bar.left, barRight: bar.right, barTop: bar.top, barBottom: bar.bottom,
		barOverflow: inner.scrollWidth - inner.clientWidth,
		pageOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
		controls,
		controlsFound: controls.map(c => c.name),
	};
})()`

func TestBrowser_NarrowTopBarKeepsEveryControlWholeAndInside(t *testing.T) {
	pages := []struct {
		name     string
		open     func(s *browserSession)
		controls []string
	}{
		{name: "search page", open: func(s *browserSession) { s.openSearchPage() },
			controls: []string{"brand", "helpOpen", "themeToggle"}},
		{name: "document page", open: func(s *browserSession) {
			s.run(chromedp.Navigate(s.documentPageURL(handbookURI, "")))
			s.waitForDocumentState("ready")
		}, controls: []string{"brand", "backToSearch", "helpOpen", "themeToggle"}},
	}
	for _, page := range pages {
		t.Run(page.name, func(t *testing.T) {
			s := startBrowserSession(t)
			s.run(chromedp.EmulateViewport(320, 568))
			page.open(s)

			g := evalJS[topbarGeometry](s, topbarGeometryJS)

			require.LessOrEqual(t, g.Viewport, 320.0, "the viewport is emulated at 320px")
			assert.Equal(t, page.controls, g.ControlsFound, "every top-bar control stays rendered")
			assert.NotEmpty(t, s.accessibleNode(".topbar .brand").Name, "the brand link keeps an accessible name")
			assert.LessOrEqual(t, g.BarOverflow, 0.0, "the top bar does not overflow sideways: %+v", g)
			assert.LessOrEqual(t, g.PageOverflow, 0.0, "the page does not scroll sideways: %+v", g)
			for _, c := range g.Controls {
				assert.GreaterOrEqual(t, c.Left, g.BarLeft, "%s starts inside the top bar: %+v", c.Name, c)
				assert.LessOrEqual(t, c.Right, g.BarRight, "%s ends inside the top bar: %+v", c.Name, c)
				assert.GreaterOrEqual(t, c.Top, g.BarTop, "%s's top is inside the top bar: %+v", c.Name, c)
				assert.LessOrEqual(t, c.Bottom, g.BarBottom, "%s's bottom is inside the top bar: %+v", c.Name, c)
				assert.LessOrEqual(t, c.Lines, 1, "%s's text stays on one line: %+v", c.Name, c)
				assert.LessOrEqual(t, c.ScrollOverflow, 0.0, "%s does not clip its content: %+v", c.Name, c)
				assert.GreaterOrEqual(t, c.Width, c.Unshrunk-0.5, "%s is not squeezed below its own width: %+v", c.Name, c)
			}
		})
	}
}
