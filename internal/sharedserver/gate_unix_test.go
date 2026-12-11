//go:build unix

package sharedserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun_GateRunsAfterTheEndpointChecksAndBeforeTheLock(t *testing.T) {
	t.Run("the gate sees the endpoint directory and no lock", func(t *testing.T) {
		dir := filepath.Join(shortTempDir(t), "ep")
		type observation struct {
			dirInfo os.FileInfo
			dirErr  error
			lockErr error
		}
		observed := make(chan observation, 1)
		gateErr := errors.New("stop at the gate")
		build, built := buildSpy(nil)

		err := Run(context.Background(), Config{
			Identity:        testIdentity,
			EndpointDir:     dir,
			LogDir:          t.TempDir(),
			CurrentIdentity: currentIsTestIdentity,
			Build:           build,
			Linger:          time.Hour,
			Gate: func(context.Context) error {
				info, dirErr := os.Stat(dir)
				_, lockErr := os.Lstat(lockFileIn(dir))
				observed <- observation{dirInfo: info, dirErr: dirErr, lockErr: lockErr}
				return gateErr
			},
		})

		require.ErrorIs(t, err, gateErr)
		o := <-observed
		require.NoError(t, o.dirErr, "the endpoint directory must exist when the gate runs")
		assert.True(t, o.dirInfo.IsDir())
		assert.ErrorIs(t, o.lockErr, os.ErrNotExist, "the gate must run before the lock file is created")
		assert.False(t, *built)
	})

	t.Run("an over-long socket path is rejected before the gate", func(t *testing.T) {
		dir := filepath.Join(shortTempDir(t), strings.Repeat("d", 120))
		gateCalled := false
		build, built := buildSpy(nil)

		err := Run(context.Background(), Config{
			Identity:        testIdentity,
			EndpointDir:     dir,
			CurrentIdentity: currentIsTestIdentity,
			Build:           build,
			Linger:          time.Hour,
			Gate:            func(context.Context) error { gateCalled = true; return nil },
		})

		require.ErrorIs(t, err, endpoint.ErrSocketPathTooLong)
		assert.False(t, gateCalled, "the gate must not run for an unusable socket path")
		assert.NoFileExists(t, lockFileIn(dir))
		assert.False(t, *built)
	})

	t.Run("a granted candidate holds the lock while it serves", func(t *testing.T) {
		dir := shortTempDir(t)
		logDir := t.TempDir()
		gateCalls := make(chan struct{}, 1)
		build, built := buildSpy(nil)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		joined := false
		// Registered after the directories, so it runs before their removal
		// even when an assertion below ends the test early.
		t.Cleanup(func() {
			cancel()
			if joined {
				return
			}
			select {
			case err := <-done:
				assert.NoError(t, err)
			case <-time.After(10 * time.Second):
				t.Error("Run did not return after cancellation")
			}
		})
		go func() {
			done <- Run(ctx, Config{
				Identity:        testIdentity,
				EndpointDir:     dir,
				LogDir:          logDir,
				CurrentIdentity: currentIsTestIdentity,
				Build:           build,
				Linger:          time.Hour,
				Gate:            func(context.Context) error { gateCalls <- struct{}{}; return nil },
			})
		}()

		socketPath := filepath.Join(dir, testIdentity+".sock")
		require.Eventually(t, func() bool {
			_, err := os.Lstat(socketPath)
			return err == nil
		}, 10*time.Second, 10*time.Millisecond, "a granted candidate must bind")
		probe := flock.New(lockFileIn(dir))
		locked, err := probe.TryLock()
		require.NoError(t, err)
		if locked {
			_ = probe.Unlock()
		}
		assert.False(t, locked, "the lock must be held while Run serves")

		cancel()
		select {
		case err := <-done:
			joined = true
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("Run did not return after cancellation")
		}
		assert.Len(t, gateCalls, 1, "the gate must run once")
		assert.True(t, *built)
	})
}

func TestRun_DeniedGateTakesNoLockAndOpensNoLog(t *testing.T) {
	dir := shortTempDir(t)
	logDir := t.TempDir()
	gateErr := errors.New("handoff denied")
	identityChecked := false
	build, built := buildSpy(nil)

	err := Run(context.Background(), Config{
		Identity:        testIdentity,
		EndpointDir:     dir,
		LogDir:          logDir,
		CurrentIdentity: func() (string, error) { identityChecked = true; return testIdentity, nil },
		Build:           build,
		Linger:          time.Hour,
		Gate:            func(context.Context) error { return gateErr },
	})

	require.ErrorIs(t, err, ErrNotGranted)
	assert.ErrorIs(t, err, gateErr, "the gate's error must be preserved")
	assert.NoFileExists(t, lockFileIn(dir), "a denied candidate must not create the lock file")
	assert.NoFileExists(t, filepath.Join(logDir, testIdentity+".log"), "a denied candidate must not open its log")
	assert.NoFileExists(t, filepath.Join(dir, testIdentity+".sock"), "a denied candidate must not bind")
	assert.False(t, identityChecked, "a denied candidate must not read the content")
	assert.False(t, *built)
}

func TestRun_GrantedCandidateThatLosesTheLockExitsSilently(t *testing.T) {
	dir := shortTempDir(t)
	logDir := t.TempDir()
	holder := flock.New(lockFileIn(dir))
	locked, err := holder.TryLock()
	require.NoError(t, err)
	require.True(t, locked)
	t.Cleanup(func() { _ = holder.Unlock() })
	gateCalled := false
	build, built := buildSpy(nil)

	err = Run(context.Background(), Config{
		Identity:        testIdentity,
		EndpointDir:     dir,
		LogDir:          logDir,
		CurrentIdentity: currentIsTestIdentity,
		Build:           build,
		Linger:          time.Hour,
		Gate:            func(context.Context) error { gateCalled = true; return nil },
	})

	require.ErrorIs(t, err, ErrLockNotAcquired)
	assert.NotErrorIs(t, err, ErrNotGranted, "a granted candidate must not be reported as denied")
	assert.True(t, gateCalled)
	assert.NoFileExists(t, filepath.Join(logDir, testIdentity+".log"), "a candidate that loses the lock must not open its log")
	assert.False(t, *built)
}
