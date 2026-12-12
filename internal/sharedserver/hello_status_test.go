package sharedserver

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeHelloLine_StatusCarriesNothingButItsKind(t *testing.T) {
	line, err := EncodeHelloLine(HelloStatus)
	require.NoError(t, err)

	assert.Equal(t, `{"hello":"status"}`+"\n", string(line))
}

func TestHelloLine_RoundTripsTheStatusKind(t *testing.T) {
	line, err := EncodeHelloLine(HelloStatus)
	require.NoError(t, err)

	decoded, err := DecodeHelloLine(line)
	require.NoError(t, err)

	assert.Equal(t, HelloLine{Kind: HelloStatus}, decoded)
}

func TestReadHelloLine_AcceptsAStatusHelloAndLeavesTheRestUnread(t *testing.T) {
	r := strings.NewReader(`{"hello":"status"}` + "\n" + "rest")

	hello, err := ReadHelloLine(r)
	require.NoError(t, err)
	assert.Equal(t, HelloLine{Kind: HelloStatus}, hello)

	rest, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Equal(t, "rest", string(rest))
}

func TestHelloLine_TheStatusKindLeavesTheOtherKindsUnchanged(t *testing.T) {
	assert.Equal(t, HelloKind("status"), HelloStatus)
	assert.Equal(t, HelloKind("session"), HelloSession)
	assert.Equal(t, HelloKind("browse"), HelloBrowse)

	session, err := EncodeHelloLine(HelloSession)
	require.NoError(t, err)
	assert.Equal(t, `{"hello":"session"}`+"\n", string(session))

	browse, err := EncodeBrowseHelloLine(25)
	require.NoError(t, err)
	assert.Equal(t, `{"hello":"browse","ui_max_results":25}`+"\n", string(browse))

	_, err = EncodeHelloLine(HelloBrowse)
	assert.Error(t, err, "a browse hello still needs its max results")
	_, err = EncodeHelloLine("bogus")
	assert.Error(t, err)
	_, err = DecodeHelloLine([]byte(`{"hello":"bogus"}`))
	assert.Error(t, err)
	_, err = DecodeHelloLine([]byte(`{"hello":"browse"}`))
	assert.Error(t, err)
}
