//go:build !unix

package app

import "context"

// HandleSharedBrowseSignals returns ctx unchanged: browse is never shared on
// this platform.
func HandleSharedBrowseSignals(ctx context.Context) (context.Context, func()) {
	return ctx, func() {}
}
