package guard_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/ontology/guard"
	"github.com/stretchr/testify/assert"
)

func injectables(n int) []guard.Injectable {
	nodes := make([]guard.Injectable, n)
	for i := range nodes {
		nodes[i] = guard.Injectable{
			ID:   ontology.NodeID(fmt.Sprintf("acdc://n/%03d", i)),
			Hash: fmt.Sprintf("h%d", i),
		}
	}
	return nodes
}

func TestFilterUnseen_FirstCallReturnsAllInInputOrder(t *testing.T) {
	nodes := []guard.Injectable{
		{ID: "acdc://z", Hash: "1"},
		{ID: "acdc://a", Hash: "2"},
		{ID: "acdc://m", Hash: "3"},
	}

	got := guard.NewLedger(8).FilterUnseen("s1", nodes)

	assert.Equal(t, nodes, got)
}

func TestFilterUnseen_RepeatCallReturnsNone(t *testing.T) {
	l := guard.NewLedger(8)
	nodes := injectables(3)
	l.FilterUnseen("s1", nodes)

	assert.Empty(t, l.FilterUnseen("s1", nodes))
}

func TestFilterUnseen_ReturnsOnlyNewAndChangedNodes(t *testing.T) {
	l := guard.NewLedger(8)
	l.FilterUnseen("s1", []guard.Injectable{
		{ID: "acdc://a", Hash: "1"},
		{ID: "acdc://b", Hash: "1"},
	})

	got := l.FilterUnseen("s1", []guard.Injectable{
		{ID: "acdc://c", Hash: "1"},
		{ID: "acdc://a", Hash: "1"},
		{ID: "acdc://b", Hash: "2"},
	})

	assert.Equal(t, []guard.Injectable{
		{ID: "acdc://c", Hash: "1"},
		{ID: "acdc://b", Hash: "2"},
	}, got)
	assert.Empty(t, l.FilterUnseen("s1", []guard.Injectable{{ID: "acdc://b", Hash: "2"}}),
		"the changed hash is recorded")
}

func TestFilterUnseen_EmptyInputReturnsEmpty(t *testing.T) {
	assert.Empty(t, guard.NewLedger(8).FilterUnseen("s1", nil))
}

func TestResetSession_ForgetsRecordedNodes(t *testing.T) {
	l := guard.NewLedger(8)
	nodes := injectables(3)
	l.FilterUnseen("s1", nodes)

	l.ResetSession("s1")

	assert.Equal(t, nodes, l.FilterUnseen("s1", nodes))
}

func TestResetSession_UnknownSessionIsANoOp(t *testing.T) {
	l := guard.NewLedger(8)
	nodes := injectables(2)
	l.FilterUnseen("s1", nodes)

	l.ResetSession("missing")

	assert.Empty(t, l.FilterUnseen("s1", nodes))
}

func TestFilterUnseen_SessionsAreIsolated(t *testing.T) {
	l := guard.NewLedger(8)
	nodes := injectables(3)
	l.FilterUnseen("s1", nodes)

	assert.Equal(t, nodes, l.FilterUnseen("s2", nodes))

	l.ResetSession("s2")
	assert.Empty(t, l.FilterUnseen("s1", nodes), "resetting s2 leaves s1 intact")
}

func TestFilterUnseen_ConcurrentCallsReturnEachNodeExactlyOnce(t *testing.T) {
	const callers = 32
	l := guard.NewLedger(8)
	nodes := injectables(200)

	results := make([][]guard.Injectable, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = l.FilterUnseen("s1", nodes)
		}()
	}
	close(start)
	wg.Wait()

	counts := make(map[ontology.NodeID]int, len(nodes))
	for _, r := range results {
		for _, n := range r {
			counts[n.ID]++
		}
	}
	for _, n := range nodes {
		assert.Equal(t, 1, counts[n.ID], "node %s", n.ID)
	}
}

func TestNewLedger_NonPositiveCapPanics(t *testing.T) {
	for _, maxSessions := range []int{0, -1} {
		t.Run(fmt.Sprint(maxSessions), func(t *testing.T) {
			assert.Panics(t, func() { guard.NewLedger(maxSessions) })
		})
	}
}

func TestFilterUnseen_CapRespected(t *testing.T) {
	const maxSessions = 3
	l := guard.NewLedger(maxSessions)
	nodes := injectables(2)
	for i := range 10 {
		l.FilterUnseen(fmt.Sprintf("s%d", i), nodes)
	}

	for i := 10 - maxSessions; i < 10; i++ {
		assert.Empty(t, l.FilterUnseen(fmt.Sprintf("s%d", i), nodes), "s%d is within the cap", i)
	}
	assert.Equal(t, nodes, l.FilterUnseen("s0", nodes), "s0 was evicted")
}

func TestFilterUnseen_EvictedSessionIsReinjected(t *testing.T) {
	l := guard.NewLedger(1)
	nodes := injectables(3)
	l.FilterUnseen("s1", nodes)
	l.FilterUnseen("s2", nodes)

	assert.Equal(t, nodes, l.FilterUnseen("s1", nodes))
}

func TestFilterUnseen_EvictsLeastRecentlyUsed(t *testing.T) {
	l := guard.NewLedger(2)
	nodes := injectables(2)
	l.FilterUnseen("s1", nodes)
	l.FilterUnseen("s2", nodes)
	l.FilterUnseen("s1", nodes) // touching s1 makes s2 the least recently used
	l.FilterUnseen("s3", nodes)

	assert.Empty(t, l.FilterUnseen("s1", nodes), "touched session survives")
	assert.Empty(t, l.FilterUnseen("s3", nodes), "newest session survives")
	assert.Equal(t, nodes, l.FilterUnseen("s2", nodes), "least recently used session was evicted")
}

func TestResetSession_FreesASlot(t *testing.T) {
	l := guard.NewLedger(2)
	nodes := injectables(2)
	l.FilterUnseen("s1", nodes)
	l.FilterUnseen("s2", nodes)

	l.ResetSession("s1")
	l.FilterUnseen("s3", nodes)

	assert.Empty(t, l.FilterUnseen("s2", nodes), "s2 kept: the reset freed a slot for s3")
	assert.Empty(t, l.FilterUnseen("s3", nodes))
}

func TestFilterUnseen_ConcurrentSessionsWithinCapReturnEachNodeOncePerSession(t *testing.T) {
	const sessions, callersPerSession = 8, 8
	l := guard.NewLedger(sessions)
	nodes := injectables(100)

	results := make([][]guard.Injectable, sessions*callersPerSession)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = l.FilterUnseen(fmt.Sprintf("s%d", i%sessions), nodes)
		}()
	}
	close(start)
	wg.Wait()

	for s := range sessions {
		counts := make(map[ontology.NodeID]int, len(nodes))
		for i := s; i < len(results); i += sessions {
			for _, n := range results[i] {
				counts[n.ID]++
			}
		}
		for _, n := range nodes {
			assert.Equal(t, 1, counts[n.ID], "session s%d node %s", s, n.ID)
		}
	}
}

func TestFilterUnseen_ConcurrentEvictionIsRaceFree(t *testing.T) {
	l := guard.NewLedger(2)
	nodes := injectables(20)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("s%d", i%6)
			l.FilterUnseen(id, nodes)
			if i%4 == 0 {
				l.ResetSession(id)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, nodes, l.FilterUnseen("fresh", nodes))
}
