package content

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// boundaryTexts returns the text each reported boundary covers.
func boundaryTexts(plain PlainText) []string {
	texts := []string{}
	for _, boundary := range plain.Boundaries() {
		texts = append(texts, plain.Text[boundary.Start:boundary.End])
	}
	return texts
}

func TestPlainTextBoundaries_ReportInsertedSeparators(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		wantText string
		want     []Boundary
		kinds    []string
	}{
		{
			name:     "block after multi-byte text",
			markdown: "# 日本\n\nΣσ ok",
			wantText: "日本 — Σσ ok",
			want:     []Boundary{{Start: 6, End: 11}},
			kinds:    []string{" — "},
		},
		{
			name:     "table cells and rows after multi-byte text",
			markdown: "| 日本 | b |\n|---|---|\n| é | d |",
			wantText: "日本 · b / é · d",
			want:     []Boundary{{Start: 6, End: 10}, {Start: 11, End: 14}, {Start: 16, End: 20}},
			kinds:    []string{" · ", " / ", " · "},
		},
		{
			name:     "strongest separator is written once where boundaries meet",
			markdown: "Intro\n\n| a | b |\n|---|---|\n| c | d |\n\nAfter",
			wantText: "Intro — a · b / c · d — After",
			want: []Boundary{
				{Start: 5, End: 10}, {Start: 11, End: 15}, {Start: 16, End: 19},
				{Start: 20, End: 24}, {Start: 25, End: 30},
			},
			kinds: []string{" — ", " · ", " / ", " · ", " — "},
		},
		{
			name:     "line break inside a block is no boundary",
			markdown: "one\ntwo",
			wantText: "one two",
			want:     []Boundary{},
			kinds:    []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain := ProjectPlainText(tt.markdown)

			require.Equal(t, tt.wantText, plain.Text)
			require.Equal(t, tt.want, plain.Boundaries())
			require.Equal(t, tt.kinds, boundaryTexts(plain))
		})
	}
}

func TestPlainTextBoundaries_IgnoreAuthoredSeparators(t *testing.T) {
	plain := ProjectPlainText("a — b · c / d\n\nΣ — e")

	require.Equal(t, "a — b · c / d — Σ — e", plain.Text)
	require.Equal(t, []Boundary{{Start: 16, End: 21}}, plain.Boundaries())
	require.Equal(t, []string{" — "}, boundaryTexts(plain))
}
