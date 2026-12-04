package sessionproxy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLedger_ACommitToARemovedOccurrenceChangesNoOther(t *testing.T) {
	l := newLedger()
	first := l.register(decodeLine(listenLine("7")))
	ended := l.resolve(decodeLine([]byte(`{"jsonrpc":"2.0","id":7,"result":{}}` + "\n")))
	acknowledged := l.resolve(decodeLine(ackLine("7")))
	l.undo(first)
	l.register(decodeLine(listenLine("7")))

	l.deliver(ended)
	l.deliver(acknowledged)
	l.undo(first)

	streams := l.open()
	assert.Len(t, streams, 1, "the successor is still open")
	assert.False(t, streams[0].acknowledged)
	assert.NotSame(t, first, streams[0])
}

func TestLedger_ACancelledRequestIsNotAnsweredOnACrash(t *testing.T) {
	for _, line := range [][]byte{
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}` + "\n"),
		listenLine("1"),
	} {
		t.Run(string(line), func(t *testing.T) {
			l := newLedger()
			l.register(decodeLine(line))

			l.cancel(l.cancellationTarget(decodeLine(cancelLine("1"))))

			assert.Empty(t, l.drain(), "no crash error")
			assert.Empty(t, l.open(), "no re-issue")
			assert.Zero(t, l.entries.Len(), "nothing is retained")
		})
	}
}

func TestLedger_AResponseAfterACancellationEndsTheRequestThatReusedItsId(t *testing.T) {
	l := newLedger()
	l.register(decodeLine([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}` + "\n")))
	l.cancel(l.cancellationTarget(decodeLine(cancelLine("1"))))
	l.register(decodeLine([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}` + "\n")))

	l.deliver(l.resolve(decodeLine([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"))))

	assert.Empty(t, l.drain())
}
