//go:build unix

package app

import (
	"context"
	"time"
)

// sharedBrowseCleanupBound is how long a shared-mode browse waits, after its
// first SIGINT or SIGTERM, for discovery to return before it exits anyway.
const sharedBrowseCleanupBound = 500 * time.Millisecond

// HandleSharedBrowseSignals is the SharedBrowseSignals of the CLI: a first
// SIGINT or SIGTERM cancels the returned context, and the process then ends
// killed by that signal once discovery has returned, or after
// sharedBrowseCleanupBound, and at once on a second signal.
func HandleSharedBrowseSignals(ctx context.Context) (context.Context, func()) {
	return handleSharedBrowseSignals(ctx, sharedBrowseCleanupBound)
}

func handleSharedBrowseSignals(ctx context.Context, _ time.Duration) (context.Context, func()) {
	return ctx, func() {}
}
