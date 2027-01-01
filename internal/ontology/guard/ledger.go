package guard

import (
	"container/list"
	"sync"

	"github.com/sha1n/mcp-acdc-server/internal/ontology"
)

// Injectable is an entity offered for injection into a session, identified by
// its node ID and the content hash of its document.
type Injectable struct {
	ID   ontology.NodeID
	Hash string
}

// Ledger records, per session, which entity versions were already injected.
// It is safe for concurrent use.
//
// At most maxSessions sessions are tracked. Recording a session beyond the cap
// evicts the least recently used one (by FilterUnseen or ResetSession access).
// Each previously seen entity can be returned again on its first encounter
// after eviction. Deduplication holds while the session remains resident and
// has not been reset.
type Ledger struct {
	mu          sync.Mutex
	maxSessions int
	sessions    map[string]*list.Element
	// lru orders sessions from most (front) to least (back) recently used.
	lru *list.List
}

type sessionEntry struct {
	id   string
	seen map[ontology.NodeID]string
}

// NewLedger returns an empty ledger that tracks at most maxSessions sessions.
// It panics if maxSessions is not positive.
func NewLedger(maxSessions int) *Ledger {
	if maxSessions <= 0 {
		panic("guard: NewLedger requires a positive maxSessions")
	}
	return &Ledger{
		maxSessions: maxSessions,
		sessions:    make(map[string]*list.Element),
		lru:         list.New(),
	}
}

// FilterUnseen returns, in input order, the nodes never recorded for the
// session or recorded with a different hash, and records them in the same
// critical section, so two concurrent calls never both return a node.
func (l *Ledger) FilterUnseen(sessionID string, nodes []Injectable) []Injectable {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := l.touch(sessionID)
	var unseen []Injectable
	for _, n := range nodes {
		if h, ok := seen[n.ID]; ok && h == n.Hash {
			continue
		}
		seen[n.ID] = n.Hash
		unseen = append(unseen, n)
	}
	return unseen
}

// ResetSession forgets everything recorded for the session.
func (l *Ledger) ResetSession(sessionID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.sessions[sessionID]; ok {
		l.lru.Remove(e)
		delete(l.sessions, sessionID)
	}
}

// touch returns the session's record, creating it if needed, marks it most
// recently used and evicts the least recently used session beyond the cap.
// The caller holds l.mu.
func (l *Ledger) touch(sessionID string) map[ontology.NodeID]string {
	if e, ok := l.sessions[sessionID]; ok {
		l.lru.MoveToFront(e)
		return e.Value.(*sessionEntry).seen
	}
	entry := &sessionEntry{id: sessionID, seen: make(map[ontology.NodeID]string)}
	l.sessions[sessionID] = l.lru.PushFront(entry)
	if l.lru.Len() > l.maxSessions {
		oldest := l.lru.Back()
		l.lru.Remove(oldest)
		delete(l.sessions, oldest.Value.(*sessionEntry).id)
	}
	return entry.seen
}
