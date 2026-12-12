package sharedserver

import (
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContentDirFromArgs_IsTheLastAbsoluteContentDirFlag(t *testing.T) {
	base := t.TempDir()
	docs, myDocs := filepath.Join(base, "docs"), filepath.Join(base, "my docs")
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "no arguments", args: nil, want: ""},
		{name: "no flag", args: []string{"acdc-mcp", "--transport", "stdio"}, want: ""},
		{name: "separate value", args: []string{"acdc-mcp", "--content-dir", docs}, want: docs},
		{name: "joined value", args: []string{"acdc-mcp", "--content-dir=" + docs}, want: docs},
		{name: "among other flags", args: []string{"acdc-mcp", "--shared-server", "--content-dir", docs, "--transport", "stdio"}, want: docs},
		{name: "value with spaces", args: []string{"acdc-mcp", "--content-dir", myDocs}, want: myDocs},
		{name: "last separate wins", args: []string{"acdc-mcp", "--content-dir=" + a, "--content-dir", b}, want: b},
		{name: "last joined wins", args: []string{"acdc-mcp", "--content-dir", a, "--content-dir=" + b}, want: b},
		{name: "relative value", args: []string{"acdc-mcp", "--content-dir", "docs"}, want: ""},
		{name: "relative joined value", args: []string{"acdc-mcp", "--content-dir=./docs"}, want: ""},
		{name: "last is relative", args: []string{"acdc-mcp", "--content-dir", a, "--content-dir", "docs"}, want: ""},
		{name: "empty joined value", args: []string{"acdc-mcp", "--content-dir="}, want: ""},
		{name: "flag without a value", args: []string{"acdc-mcp", "--content-dir"}, want: ""},
		{name: "last flag without a value", args: []string{"acdc-mcp", "--content-dir", a, "--content-dir"}, want: ""},
		{name: "another flag as the value", args: []string{"acdc-mcp", "--content-dir", "--transport"}, want: ""},
		{name: "longer flag name", args: []string{"acdc-mcp", "--content-dir-extra=" + a, "--content-dirs", b}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, contentDirFromArgs(tt.args))
		})
	}
}

// procStatLine is a /proc/<pid>/stat line whose comm is comm and whose
// field 22, the start time, is startTime.
func procStatLine(comm, startTime string) string {
	return fmt.Sprintf("4242 (%s) S 1 4242 4242 0 -1 4194304 100 0 0 0 1 2 0 0 20 0 1 0 %s 12345678 200 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0\n", comm, startTime)
}

func TestParseProcStatStartTicks_ReadsField22(t *testing.T) {
	tests := []struct {
		name string
		stat string
		want uint64
	}{
		{name: "plain comm", stat: procStatLine("acdc-mcp", "987654"), want: 987654},
		{name: "comm with spaces", stat: procStatLine("acdc mcp server", "1"), want: 1},
		{name: "comm with parentheses", stat: procStatLine("a) S 1 2 (b", "31337"), want: 31337},
		{name: "comm of closing parentheses", stat: procStatLine("))", "77"), want: 77},
		{name: "empty comm", stat: procStatLine("", "5"), want: 5},
		{name: "without a trailing newline", stat: "4242 (x) S 1 4242 4242 0 -1 4194304 100 0 0 0 1 2 0 0 20 0 1 0 64", want: 64},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseProcStatStartTicks([]byte(tt.stat))

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseProcStatStartTicks_RejectsAMalformedLine(t *testing.T) {
	tests := []struct {
		name string
		stat string
	}{
		{name: "empty", stat: ""},
		{name: "no comm", stat: "4242 S 1 4242 4242 0 -1 4194304 100 0 0 0 1 2 0 0 20 0 1 0 64"},
		{name: "unclosed comm", stat: "4242 (x S 1 4242 4242 0 -1 4194304 100 0 0 0 1 2 0 0 20 0 1 0 64"},
		{name: "too few fields", stat: "4242 (x) S 1 4242 4242 0 -1 4194304 100 0 0 0 1 2 0 0 20 0 1 0"},
		{name: "start time not a number", stat: procStatLine("x", "soon")},
		{name: "negative start time", stat: procStatLine("x", "-5")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseProcStatStartTicks([]byte(tt.stat))

			assert.Error(t, err)
		})
	}
}

func TestParseBootTime_ReadsTheBtimeLine(t *testing.T) {
	longIntr := "intr " + strings.Repeat("0 ", 40*1024) + "\n"
	require.Greater(t, len(longIntr), 80*1024)
	tests := []struct {
		name string
		stat string
	}{
		{name: "a short stat", stat: "cpu  1 2 3 4\nintr 10 0 1\nctxt 99\nbtime 1700000000\nprocesses 7\n"},
		{name: "after an intr line longer than 64 KiB", stat: "cpu  1 2 3 4\n" + longIntr + "ctxt 99\nbtime 1700000000\nprocesses 7\n"},
		{name: "without a trailing newline", stat: "ctxt 99\nbtime 1700000000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseBootTime(strings.NewReader(tt.stat))

			require.NoError(t, err)
			assert.Equal(t, time.Unix(1700000000, 0), got)
		})
	}
}

func TestParseBootTime_RejectsAStatWithoutAValidBtime(t *testing.T) {
	tests := []struct {
		name string
		stat string
	}{
		{name: "empty", stat: ""},
		{name: "no btime", stat: "cpu  1 2 3 4\nintr 10 0 1\nprocesses 7\n"},
		{name: "btime not a number", stat: "btime soon\n"},
		{name: "btime without a value", stat: "btime \n"},
		{name: "btime beyond int64", stat: "btime 9223372036854775808\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseBootTime(strings.NewReader(tt.stat))

			assert.Error(t, err)
		})
	}
}

// bufioDefaultSize is the buffer size of bufio.NewReader.
const bufioDefaultSize = 4096

// A "btime " that starts a fragment of a line but not the line itself is
// not the btime line.
func TestParseBootTime_SkipsABtimeInsideALongLine(t *testing.T) {
	stat := strings.Repeat("x", bufioDefaultSize) + "btime 1\nbtime 2"

	got, err := parseBootTime(strings.NewReader(stat))

	require.NoError(t, err)
	assert.Equal(t, time.Unix(2, 0), got)
}

func TestParseBootTime_FailsOnAFailedRead(t *testing.T) {
	r := io.MultiReader(strings.NewReader("btime 1700"), iotest.ErrReader(io.ErrUnexpectedEOF))

	got, err := parseBootTime(r)

	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.True(t, got.IsZero(), "boot time %v", got)
}

// maxStartTicks is the largest count of USER_HZ clock ticks a time.Duration
// holds.
const maxStartTicks = uint64(math.MaxInt64 / int64(time.Second/userHZ))

func TestStartTimeFromTicks_AddsTheTicksToTheBootTime(t *testing.T) {
	boot := time.Unix(1700000000, 0)
	tests := []struct {
		name  string
		ticks uint64
		want  time.Time
	}{
		{name: "zero", ticks: 0, want: boot},
		{name: "whole seconds", ticks: 300, want: boot.Add(3 * time.Second)},
		{name: "a fraction of a second", ticks: 1234, want: boot.Add(12340 * time.Millisecond)},
		{name: "the largest count", ticks: maxStartTicks, want: boot.Add(time.Duration(maxStartTicks) * (time.Second / userHZ))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := startTimeFromTicks(boot, tt.ticks)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStartTimeFromTicks_RejectsACountBeyondTheDurationRange(t *testing.T) {
	for name, ticks := range map[string]uint64{
		"one beyond the largest": maxStartTicks + 1,
		"beyond int64":           math.MaxInt64 + 1,
		"the largest uint64":     math.MaxUint64,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := startTimeFromTicks(time.Unix(1700000000, 0), ticks)

			assert.Error(t, err)
		})
	}
}
