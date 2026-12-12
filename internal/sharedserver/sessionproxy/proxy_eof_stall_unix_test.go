//go:build unix

package sessionproxy_test

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A shared server that is slow to start reading after host stdin ends must
// still get the line whose write was already in progress, and a cut must not
// pass for a clean end (issue #314).
func TestRun_StdinEOFSlowReaderStillGetsTheLineInProgress(t *testing.T) {
	host, conn := attachedProxy(t)
	last := fmt.Sprintf("{\"id\":6,\"pad\":%q}\n", strings.Repeat("x", 1<<20))
	host.write(last)

	require.NoError(t, host.stdin.Close())

	// The relay is mid-write on a 1 MiB line; the server reads nothing for a
	// while, longer than proxyTestDeadline is short but well inside the exit
	// budget the session is allowed.
	time.Sleep(350 * time.Millisecond)

	require.NoError(t, conn.conn.SetReadDeadline(time.Now().Add(proxyTestDeadline)))
	received, err := io.ReadAll(conn.lines)
	require.NoError(t, err, "the session proxy closed the connection after the last line")
	t.Logf("relay result: %v", host.result())
	assert.True(t, last == string(received), "a slow but healthy server gets the line in progress: received %d of %d bytes", len(received), len(last))
}
