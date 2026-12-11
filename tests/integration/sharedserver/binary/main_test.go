//go:build unix

package binary

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
)

// runLeftoverSettle bounds the wait for this run's processes to end after
// every test, whose leak guards have already awaited their lock holders.
const runLeftoverSettle = 5 * time.Second

var acdcBinary string

func TestMain(m *testing.M) {
	os.Exit(runWithBuiltBinary(m))
}

func runWithBuiltBinary(m *testing.M) int {
	if _, err := testkit.ReportSuspectedLeftovers(os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "binary tier: failed to scan for leftovers of other runs: %v\n", err)
	}
	dir, err := os.MkdirTemp("", "acdc-binary-tier-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "binary tier: failed to create the build dir: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	acdcBinary, err = testkit.BuildBinary(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "binary tier: failed to build acdc-mcp: %v\n", err)
		return 1
	}
	code := m.Run()
	leftovers, err := testkit.ReportRunLeftovers(os.Stderr, append([]string{acdcBinary}, testkit.BinaryCopies()...), runLeftoverSettle)
	if err != nil {
		fmt.Fprintf(os.Stderr, "binary tier: failed to scan for leftovers of this run: %v\n", err)
	}
	if code == 0 && (err != nil || leftovers > 0) {
		return 1
	}
	return code
}
