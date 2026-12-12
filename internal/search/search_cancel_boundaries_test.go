package search

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLabels_CancelledContext(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			service, counting := countingService(t)

			counts, err := service.Labels(done.ctx(t), "do", 10)

			require.ErrorIs(t, err, done.want)
			require.Nil(t, counts)
			require.Zero(t, counting.searches.Load(), "a done context must not reach the index")
		})
	}
}

func TestLabelledSearchAndLabels_CancelledContextBeforeFirstIndex(t *testing.T) {
	for _, done := range doneContexts() {
		t.Run(done.name, func(t *testing.T) {
			service := NewService(testSettings())
			t.Cleanup(service.Close)

			resultsPage, err := service.LabelledSearch(done.ctx(t), "", []string{"docs"}, 10)
			results := resultsPage.Hits
			require.ErrorIs(t, err, done.want)
			require.Nil(t, results)

			counts, err := service.Labels(done.ctx(t), "", 10)
			require.ErrorIs(t, err, done.want)
			require.Nil(t, counts)
		})
	}
}
