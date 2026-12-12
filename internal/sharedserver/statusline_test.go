package sharedserver

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fullTestStatusLine() StatusLine {
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	attached := time.Date(2026, 1, 2, 3, 5, 6, 0, time.UTC)
	live := true
	return StatusLine{
		Identity:    testIdentity,
		State:       StatusReady,
		Version:     "1.2.3",
		StartedAt:   &started,
		ViewersLive: &live,
		UIURL:       "http://127.0.0.1:4321/ui/",
		LogPath:     "/var/log/acdc/x.log",
		Settings:    map[string]any{"content_dir": "/srv/content", "search.max_results": 10, "cross_ref": true},
		Clients: []StatusClient{
			{SessionID: "0a1b2c3d", ProxyPID: 4242, HostName: "claude-code", HostVersion: "2.0.1", AttachedAt: &attached},
			{SessionID: "deadbeef"},
		},
	}
}

const fullTestStatusJSON = `{
	"identity": "0123456789abcdef0123456789abcdef",
	"state": "ready",
	"version": "1.2.3",
	"started_at": "2026-01-02T03:04:05Z",
	"viewers_live": true,
	"ui_url": "http://127.0.0.1:4321/ui/",
	"log_path": "/var/log/acdc/x.log",
	"settings": {"content_dir": "/srv/content", "search.max_results": 10, "cross_ref": true},
	"clients": [
		{"session_id": "0a1b2c3d", "proxy_pid": 4242, "host_name": "claude-code", "host_version": "2.0.1", "attached_at": "2026-01-02T03:05:06Z"},
		{"session_id": "deadbeef"}
	]
}`

// requireOneLine asserts that encoded is one line ended by its only newline
// and returns it without the newline.
func requireOneLine(t *testing.T, encoded []byte) string {
	t.Helper()
	require.True(t, strings.HasSuffix(string(encoded), "\n"), "a status line ends with a newline")
	line := strings.TrimSuffix(string(encoded), "\n")
	require.NotContains(t, line, "\n", "a status line is one line")
	return line
}

func decodeToMap(t *testing.T, line string) map[string]any {
	t.Helper()
	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &fields))
	return fields
}

func TestStatusStates_AreTheWireValues(t *testing.T) {
	assert.Equal(t, "ready", StatusReady)
	assert.Equal(t, "building", StatusBuilding)
}

func TestEncodeStatusLine_IsOneJSONObjectOnOneLineWithTheWireFieldNames(t *testing.T) {
	encoded, err := EncodeStatusLine(fullTestStatusLine())
	require.NoError(t, err)

	assert.JSONEq(t, fullTestStatusJSON, requireOneLine(t, encoded))
}

func TestEncodeStatusLine_OmitsEveryUnsetOptionalField(t *testing.T) {
	encoded, err := EncodeStatusLine(StatusLine{Identity: testIdentity, State: StatusBuilding})
	require.NoError(t, err)

	fields := decodeToMap(t, requireOneLine(t, encoded))
	assert.Equal(t, testIdentity, fields["identity"])
	assert.Equal(t, "building", fields["state"])
	for _, optional := range []string{"version", "started_at", "viewers_live", "ui_url", "log_path"} {
		assert.NotContains(t, fields, optional)
	}
	assert.Nil(t, fields["settings"], "nil settings are not reported")
	assert.Nil(t, fields["clients"], "nil clients are not reported")
}

func TestEncodeStatusLine_ReportsAViewerThatIsNotLive(t *testing.T) {
	live := false

	encoded, err := EncodeStatusLine(StatusLine{Identity: testIdentity, State: StatusReady, ViewersLive: &live})
	require.NoError(t, err)

	fields := decodeToMap(t, requireOneLine(t, encoded))
	assert.Equal(t, false, fields["viewers_live"], "a known false is reported, not omitted")
}

func TestEncodeStatusLine_EmptySettingsAndClientsAreReportedAsEmpty(t *testing.T) {
	encoded, err := EncodeStatusLine(StatusLine{Identity: testIdentity, State: StatusReady, Settings: map[string]any{}, Clients: []StatusClient{}})
	require.NoError(t, err)

	line := requireOneLine(t, encoded)
	assert.Contains(t, line, `"settings":{}`)
	assert.Contains(t, line, `"clients":[]`)
}

// A server's PID is read from the socket peer credentials, so no status line
// may carry a self-reported one.
func TestEncodeStatusLine_EmitsNoPIDOfTheServer(t *testing.T) {
	encoded, err := EncodeStatusLine(fullTestStatusLine())
	require.NoError(t, err)

	fields := decodeToMap(t, requireOneLine(t, encoded))
	assert.NotContains(t, fields, "pid")
	for _, client := range fields["clients"].([]any) {
		assert.NotContains(t, client, "pid")
	}
}

func TestStatusLine_RoundTrips(t *testing.T) {
	want := fullTestStatusLine()
	encoded, err := EncodeStatusLine(want)
	require.NoError(t, err)

	got, err := DecodeStatusLine(encoded)
	require.NoError(t, err)

	assert.Equal(t, want.Identity, got.Identity)
	assert.Equal(t, want.State, got.State)
	assert.Equal(t, want.Version, got.Version)
	require.NotNil(t, got.StartedAt)
	assert.True(t, want.StartedAt.Equal(*got.StartedAt))
	require.NotNil(t, got.ViewersLive)
	assert.True(t, *got.ViewersLive)
	assert.Equal(t, want.UIURL, got.UIURL)
	assert.Equal(t, want.LogPath, got.LogPath)
	assert.Equal(t, map[string]any{"content_dir": "/srv/content", "search.max_results": float64(10), "cross_ref": true}, got.Settings)
	require.Len(t, got.Clients, 2)
	first := got.Clients[0]
	assert.Equal(t, "0a1b2c3d", first.SessionID)
	assert.Equal(t, 4242, first.ProxyPID)
	assert.Equal(t, "claude-code", first.HostName)
	assert.Equal(t, "2.0.1", first.HostVersion)
	require.NotNil(t, first.AttachedAt)
	assert.True(t, want.Clients[0].AttachedAt.Equal(*first.AttachedAt))
	assert.Equal(t, StatusClient{SessionID: "deadbeef"}, got.Clients[1])
}

func TestDecodeStatusLine_ReadsTheWireFieldNames(t *testing.T) {
	got, err := DecodeStatusLine([]byte(strings.ReplaceAll(strings.ReplaceAll(fullTestStatusJSON, "\n", ""), "\t", "")))
	require.NoError(t, err)

	reencoded, err := EncodeStatusLine(got)
	require.NoError(t, err)
	assert.JSONEq(t, fullTestStatusJSON, string(reencoded))
}

func TestDecodeStatusLine_NeedsOnlyIdentityAndState(t *testing.T) {
	for _, line := range []string{
		`{"identity":"` + testIdentity + `","state":"ready"}`,
		`{"identity":"` + testIdentity + `","state":"ready"}` + "\n",
	} {
		got, err := DecodeStatusLine([]byte(line))
		require.NoError(t, err, line)

		assert.Equal(t, StatusLine{Identity: testIdentity, State: StatusReady}, got)
	}
}

func TestDecodeStatusLine_RejectsInvalidLines(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "empty", line: ""},
		{name: "only a newline", line: "\n"},
		{name: "not JSON", line: "status\n"},
		{name: "JSON array", line: `[]`},
		{name: "empty object", line: `{}`},
		{name: "missing identity", line: `{"state":"ready"}`},
		{name: "empty identity", line: `{"identity":"","state":"ready"}`},
		{name: "identity too short", line: `{"identity":"0123456789abcdef","state":"ready"}`},
		{name: "identity in upper case", line: `{"identity":"0123456789ABCDEF0123456789ABCDEF","state":"ready"}`},
		{name: "identity escaping the directory", line: `{"identity":"../../../../../../../../etc/passwd","state":"ready"}`},
		{name: "missing state", line: `{"identity":"` + testIdentity + `"}`},
		{name: "empty state", line: `{"identity":"` + testIdentity + `","state":""}`},
		{name: "session ready line", line: `{"ready":true,"session":"0a1b2c3d","log":""}`},
		{name: "browse ready line", line: `{"ready":true,"log":"","ui_url":"http://127.0.0.1:4321/ui/"}`},
		{name: "hello line", line: `{"hello":"status"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeStatusLine([]byte(tt.line))
			assert.Error(t, err)
		})
	}
}

func TestDecodeStatusLine_IgnoresUnknownFields(t *testing.T) {
	line := `{"identity":"` + testIdentity + `","state":"ready","pid":7,"future":{"nested":[1,2]},"clients":[{"session_id":"0a1b2c3d","future":true}]}`

	got, err := DecodeStatusLine([]byte(line))
	require.NoError(t, err)

	assert.Equal(t, StatusLine{Identity: testIdentity, State: StatusReady, Clients: []StatusClient{{SessionID: "0a1b2c3d"}}}, got)
}

func TestDecodeStatusLine_AcceptsAnUnknownStateAsIs(t *testing.T) {
	got, err := DecodeStatusLine([]byte(`{"identity":"` + testIdentity + `","state":"draining"}`))
	require.NoError(t, err)

	assert.Equal(t, "draining", got.State)
}

func TestDecodeStatusLine_TellsUnreportedFromEmptyClientsAndSettings(t *testing.T) {
	prefix := `{"identity":"` + testIdentity + `","state":"ready"`
	tests := []struct {
		name         string
		line         string
		wantReported bool
	}{
		{name: "absent", line: prefix + `}`},
		{name: "null", line: prefix + `,"settings":null,"clients":null}`},
		{name: "empty", line: prefix + `,"settings":{},"clients":[]}`, wantReported: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeStatusLine([]byte(tt.line))
			require.NoError(t, err)

			assert.Empty(t, got.Settings)
			assert.Empty(t, got.Clients)
			if tt.wantReported {
				assert.NotNil(t, got.Settings, "an empty settings object is a report of no settings")
				assert.NotNil(t, got.Clients, "an empty clients array is a report of no attached session")
				return
			}
			assert.Nil(t, got.Settings)
			assert.Nil(t, got.Clients)
		})
	}
}

func TestDecodeStatusLine_KeepsTheNativeTypesOfSettings(t *testing.T) {
	line := `{"identity":"` + testIdentity + `","state":"ready","settings":{"content_dir":"/srv","cross_ref":false,"search.max_results":10,"search.title_boost":2.5,"shared_server.linger":"30s"}}`

	got, err := DecodeStatusLine([]byte(line))
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"content_dir":          "/srv",
		"cross_ref":            false,
		"search.max_results":   float64(10),
		"search.title_boost":   2.5,
		"shared_server.linger": "30s",
	}, got.Settings)
}

func TestMaxStatusLineLength_IsOneMebibyte(t *testing.T) {
	assert.Equal(t, 1<<20, MaxStatusLineLength)
}

// A status line is answered on a connection the server then closes, but the
// reader must not depend on that close to return.
func TestReadStatusLine_ReturnsAtTheNewlineWithoutWaitingForEOF(t *testing.T) {
	encoded, err := EncodeStatusLine(fullTestStatusLine())
	require.NoError(t, err)
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	go func() { _, _ = writer.Write(encoded) }()

	type result struct {
		line StatusLine
		err  error
	}
	read := make(chan result, 1)
	go func() {
		line, err := ReadStatusLine(reader)
		read <- result{line, err}
	}()

	select {
	case got := <-read:
		require.NoError(t, got.err)
		assert.Equal(t, testIdentity, got.line.Identity)
		assert.Equal(t, StatusReady, got.line.State)
		assert.Len(t, got.line.Clients, 2)
	case <-time.After(10 * time.Second):
		t.Fatal("ReadStatusLine waited past the newline")
	}
}

func TestReadStatusLine_DecodesOnlyTheFirstLine(t *testing.T) {
	input := `{"identity":"` + testIdentity + `","state":"ready"}` + "\n" + `{"identity":"` + testIdentity + `","state":"building"}` + "\n"

	got, err := ReadStatusLine(strings.NewReader(input))
	require.NoError(t, err)

	assert.Equal(t, StatusReady, got.State)
}

func TestReadStatusLine_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "cut short", input: `{"identity":"` + testIdentity + `","sta`},
		{name: "empty line", input: "\n"},
		{name: "not JSON", input: "nonsense\n"},
		{name: "not a status line", input: `{"ready":true,"session":"0a1b2c3d","log":""}` + "\n"},
		{name: "invalid identity", input: `{"identity":"nope","state":"ready"}` + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadStatusLine(strings.NewReader(tt.input))
			assert.Error(t, err)
		})
	}
}

// paddedStatusLine returns a valid status line, newline included, of exactly
// length bytes.
func paddedStatusLine(t *testing.T, length int) string {
	t.Helper()
	prefix := `{"identity":"` + testIdentity + `","state":"ready","version":"`
	suffix := `"}` + "\n"
	padding := length - len(prefix) - len(suffix)
	require.Positive(t, padding)
	return prefix + strings.Repeat("v", padding) + suffix
}

func TestReadStatusLine_AcceptsALongLineWithinTheLimit(t *testing.T) {
	input := paddedStatusLine(t, MaxStatusLineLength-1024)

	got, err := ReadStatusLine(strings.NewReader(input))
	require.NoError(t, err)

	assert.Equal(t, testIdentity, got.Identity)
	assert.Len(t, got.Version, len(input)-len(`{"identity":"`+testIdentity+`","state":"ready","version":""}`+"\n"))
}

func TestReadStatusLine_RejectsALineOverTheLimit(t *testing.T) {
	input := paddedStatusLine(t, MaxStatusLineLength+1024)

	_, err := ReadStatusLine(strings.NewReader(input))

	assert.Error(t, err)
}

type endlessReader struct{ consumed int }

func (r *endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.consumed += len(p)
	return len(p), nil
}

func TestReadStatusLine_StopsReadingAtTheLimit(t *testing.T) {
	source := &endlessReader{}
	read := make(chan error, 1)
	go func() {
		_, err := ReadStatusLine(source)
		read <- err
	}()

	select {
	case err := <-read:
		require.Error(t, err)
		assert.LessOrEqual(t, source.consumed, MaxStatusLineLength, "at most MaxStatusLineLength bytes may be read")
	case <-time.After(30 * time.Second):
		t.Fatal("ReadStatusLine never gave up on a line without an end")
	}
}
