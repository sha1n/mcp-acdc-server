//go:build unix

package binary

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBinary_AfterASIGKILLOfTheSharedServerTheSessionsNextRequestSucceedsOnANewServer(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)

	require.NoError(t, s.owned.HardKill())

	crashed, _ := s.requireNextRequestRecovers(t, deadline)
	assert.True(t, crashed.Stopped.IsZero(), "a killed shared server writes no stopped entry")
	endSession(t, s.launch, deadline)
}
