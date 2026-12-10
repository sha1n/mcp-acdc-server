package sessionproxy

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const successorListen = `{"jsonrpc":"2.0","id":7,"method":"subscriptions/listen","params":{"notifications":{"promptsListChanged":true}}}` + "\n"

func relayResponse(l *ledger, id string) {
	l.deliver(l.resolve(decodeLine([]byte(`{"jsonrpc":"2.0","id":` + id + `,"result":{}}` + "\n"))))
}

func TestTrackingWriter_AResponseRelayedBeforeACancellationWriteReturnedEndsTheSuccessor(t *testing.T) {
	l := newLedger()
	opened := trackingWriter{conn: answeringConn{answer: func([]byte) {}}, ledger: l}
	_, err := opened.Write(listenLine("7"))
	require.NoError(t, err)
	_, err = opened.Write([]byte(successorListen))
	require.NoError(t, err)
	cancelling := trackingWriter{conn: answeringConn{answer: func([]byte) { relayResponse(l, "7") }}, ledger: l}

	_, err = cancelling.Write(cancelLine("7"))
	require.NoError(t, err)

	assert.Empty(t, openLines(l), "the host took the response for the successor's end")
}

func TestTrackingWriter_ACancellationWhoseWriteFailedLeavesItsTargetOutstanding(t *testing.T) {
	l := newLedger()
	opened := trackingWriter{conn: answeringConn{answer: func([]byte) {}}, ledger: l}
	_, err := opened.Write(listenLine("7"))
	require.NoError(t, err)
	_, err = opened.Write([]byte(successorListen))
	require.NoError(t, err)
	failed := trackingWriter{conn: answeringConn{err: errors.New("broken pipe")}, ledger: l}

	_, err = failed.Write(cancelLine("7"))
	require.Error(t, err)
	relayResponse(l, "7")

	assert.Equal(t, []string{successorListen}, openLines(l), "the response ended the stream the unsent cancellation named")
}
