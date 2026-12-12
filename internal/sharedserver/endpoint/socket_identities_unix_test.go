//go:build unix

package endpoint

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	firstSocketIdentity  = "00000000000000000000000000000001"
	secondSocketIdentity = "00000000000000000000000000000002"
	thirdSocketIdentity  = "00000000000000000000000000000003"
)

// bindTestSocket leaves a socket entry at path. A closed listener leaves the
// same kind of entry as a live one, which is all a directory scan sees.
func bindTestSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	require.NoError(t, err)
	listener.SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = listener.Close() })
}

func TestSocketIdentities_AnEmptyDirectoryHasNone(t *testing.T) {
	endpoint, _ := openTestEndpoint(t)

	identities, err := endpoint.SocketIdentities()

	require.NoError(t, err)
	assert.Empty(t, identities)
}

func TestSocketIdentities_ReturnsTheIdentitiesOfSocketEntriesSorted(t *testing.T) {
	endpoint, dir := openTestEndpoint(t)
	for _, identity := range []string{thirdSocketIdentity, firstSocketIdentity, testIdentity, secondSocketIdentity} {
		bindTestSocket(t, filepath.Join(dir, identity+".sock"))
	}

	identities, err := endpoint.SocketIdentities()

	require.NoError(t, err)
	assert.Equal(t, []string{firstSocketIdentity, secondSocketIdentity, thirdSocketIdentity, testIdentity}, identities)
}

func TestSocketIdentities_CountsAStaleSocketLeftByAClosedListener(t *testing.T) {
	endpoint, dir := openTestEndpoint(t)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, testIdentity+".sock"), Net: "unix"})
	require.NoError(t, err)
	listener.SetUnlinkOnClose(false)
	require.NoError(t, listener.Close())

	identities, err := endpoint.SocketIdentities()

	require.NoError(t, err)
	assert.Equal(t, []string{testIdentity}, identities)
}

func TestSocketIdentities_SkipsEverythingThatIsNotASocketNamedForAnIdentity(t *testing.T) {
	endpoint, dir := openTestEndpoint(t)
	bindTestSocket(t, filepath.Join(dir, firstSocketIdentity+".sock"))

	// Entries of the wrong type under a valid socket name.
	require.NoError(t, os.Symlink(filepath.Join(dir, firstSocketIdentity+".sock"), filepath.Join(dir, secondSocketIdentity+".sock")), "symlink to a socket")
	require.NoError(t, os.WriteFile(filepath.Join(dir, thirdSocketIdentity+".sock"), nil, 0o600), "regular file")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "00000000000000000000000000000004.sock"), 0o700), "directory")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "00000000000000000000000000000005.sock")), "dangling symlink")

	// Lock files, with and without a socket beside them.
	require.NoError(t, os.WriteFile(filepath.Join(dir, firstSocketIdentity+".lock"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "00000000000000000000000000000006.lock"), nil, 0o600))

	// Sockets whose name is not a valid identity followed by ".sock".
	for _, name := range []string{
		"short.sock",
		strings.ToUpper("0000000000000000000000000000000a") + ".sock",
		"0000000000000000000000000000000g.sock",
		"000000000000000000000000000000077.sock",
		"00000000000000000000000000000008",
		"00000000000000000000000000000009.socket",
		"0000000000000000000000000000000b.sock.old",
		".sock",
	} {
		bindTestSocket(t, filepath.Join(dir, name))
	}

	identities, err := endpoint.SocketIdentities()

	require.NoError(t, err)
	assert.Equal(t, []string{firstSocketIdentity}, identities)
}

func TestSocketIdentities_LeavesTheDirectoryUnchanged(t *testing.T) {
	endpoint, dir := openTestEndpoint(t)
	bindTestSocket(t, filepath.Join(dir, firstSocketIdentity+".sock"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, firstSocketIdentity+".lock"), nil, 0o600))
	names := func() []string {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	before := names()

	_, err := endpoint.SocketIdentities()

	require.NoError(t, err)
	assert.Equal(t, before, names())
}

func TestSocketIdentities_TheZeroEndpointHasNone(t *testing.T) {
	var endpoint Endpoint

	identities, err := endpoint.SocketIdentities()

	require.Error(t, err)
	assert.Empty(t, identities)
}
