package sessionproxy

import (
	"sync"
	"time"
)

// The helpers in this file are exported so that the sessionproxy_test
// package, which drives Run and Browse from outside, can script attempts too.

// FakeAttempt is an attempt the test grants or retires by hand. It never
// resolves on its own.
type FakeAttempt struct {
	mu                  sync.Mutex
	granted             chan struct{}
	retired             chan struct{}
	abandoned           chan struct{}
	isGranted           bool
	isRetired           bool
	retirement          Retirement
	abandons            int
	abandonedAfterGrant bool
}

func NewFakeAttempt() *FakeAttempt {
	return &FakeAttempt{granted: make(chan struct{}), retired: make(chan struct{}), abandoned: make(chan struct{})}
}

func (a *FakeAttempt) Granted() <-chan struct{} { return a.granted }

func (a *FakeAttempt) Retired() <-chan struct{} { return a.retired }

func (a *FakeAttempt) Retirement() Retirement {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.retirement
}

func (a *FakeAttempt) Abandon() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.abandons == 0 {
		close(a.abandoned)
	}
	a.abandons++
	if a.isGranted {
		a.abandonedAfterGrant = true
	}
}

// Grant closes Granted; once it has returned, any Abandon is recorded as an
// abandon after the grant.
func (a *FakeAttempt) Grant() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.isGranted {
		a.isGranted = true
		close(a.granted)
	}
}

// Retire records r and closes Retired.
func (a *FakeAttempt) Retire(r Retirement) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.isRetired {
		a.isRetired = true
		a.retirement = r
		close(a.retired)
	}
}

func (a *FakeAttempt) Abandons() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.abandons
}

func (a *FakeAttempt) AbandonedAfterGrant() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.abandonedAfterGrant
}

// AbandonCalled closes at the first Abandon.
func (a *FakeAttempt) AbandonCalled() <-chan struct{} { return a.abandoned }

// SpawnRecord is one call of a recorded spawn.
type SpawnRecord struct {
	Identity string
	GrantBy  time.Time
	At       time.Time
	Attempt  *FakeAttempt
}

// Budget is the grant budget the spawn was given.
func (r SpawnRecord) Budget() time.Duration { return r.GrantBy.Sub(r.At) }

// SpawnRecorder records every spawn with the time it happened and returns
// the attempt its script makes for it.
type SpawnRecorder struct {
	mu      sync.Mutex
	now     func() time.Time
	next    func(n int) *FakeAttempt
	onSpawn func(n int)
	records []SpawnRecord
	spawned chan *FakeAttempt
}

// NewSpawnRecorder returns a recorder that stamps spawns with now and
// returns next(n) for the n-th spawn, counting from 1; a nil next returns
// attempts that never resolve on their own.
func NewSpawnRecorder(now func() time.Time, next func(n int) *FakeAttempt) *SpawnRecorder {
	if next == nil {
		next = func(int) *FakeAttempt { return NewFakeAttempt() }
	}
	return &SpawnRecorder{now: now, next: next, spawned: make(chan *FakeAttempt, 256)}
}

// OnSpawn runs f with the spawn's number after it is recorded, before the
// attempt is returned.
func (r *SpawnRecorder) OnSpawn(f func(n int)) { r.onSpawn = f }

func (r *SpawnRecorder) Spawn(identity string, grantBy time.Time) Attempt {
	r.mu.Lock()
	n := len(r.records) + 1
	a := r.next(n)
	r.records = append(r.records, SpawnRecord{Identity: identity, GrantBy: grantBy, At: r.now(), Attempt: a})
	onSpawn := r.onSpawn
	r.mu.Unlock()
	if onSpawn != nil {
		onSpawn(n)
	}
	r.spawned <- a
	return a
}

func (r *SpawnRecorder) Records() []SpawnRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SpawnRecord(nil), r.records...)
}

func (r *SpawnRecorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.records)
}

// Spawned yields each attempt as it is spawned.
func (r *SpawnRecorder) Spawned() <-chan *FakeAttempt { return r.spawned }

// AttemptOf adapts a spawn stub written before attempts existed: an error
// becomes FailedAttempt(err), and nil an attempt that is already granted and
// never retires.
func AttemptOf(start func(identity string) error) func(identity string, grantBy time.Time) Attempt {
	return func(identity string, _ time.Time) Attempt {
		if err := start(identity); err != nil {
			return FailedAttempt(err)
		}
		a := NewFakeAttempt()
		a.Grant()
		return a
	}
}

var attemptOf = AttemptOf
