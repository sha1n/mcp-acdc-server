package sharedserver

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const contentDirFlag = "--content-dir"

// userHZ is the unit of the times in /proc: the kernel reports them in
// USER_HZ, which is 100 on every architecture Go supports, whatever the
// kernel's own HZ is. Go offers no sysconf(_SC_CLK_TCK) without cgo.
const userHZ = 100

var (
	errMalformedProcStat    = errors.New("malformed /proc/<pid>/stat")
	errNoBootTime           = errors.New("no btime in /proc/stat")
	errStartTicksOutOfRange = errors.New("process start time beyond the duration range")
)

// contentDirFromArgs returns the value of the last --content-dir flag of
// args, given as "--content-dir <v>" or "--content-dir=<v>", or "" when
// there is none or that value is not an absolute path.
func contentDirFromArgs(args []string) string {
	found, value := false, ""
	for i, arg := range args {
		switch {
		case arg == contentDirFlag:
			found, value = true, ""
			if i+1 < len(args) {
				value = args[i+1]
			}
		case strings.HasPrefix(arg, contentDirFlag+"="):
			found, value = true, strings.TrimPrefix(arg, contentDirFlag+"=")
		}
	}
	if !found || !filepath.IsAbs(value) {
		return ""
	}
	return value
}

// parseProcStatStartTicks returns the start time of a process, in clock
// ticks since boot, from the content of its /proc/<pid>/stat.
func parseProcStatStartTicks(stat []byte) (uint64, error) {
	// The comm (field 2) may hold spaces and parentheses, so the fields
	// after it are counted from its last closing parenthesis.
	if bytes.IndexByte(stat, '(') < 0 {
		return 0, errMalformedProcStat
	}
	commEnd := bytes.LastIndexByte(stat, ')')
	if commEnd < 0 {
		return 0, errMalformedProcStat
	}
	// The fields after the comm start at field 3; the start time is field 22.
	const startTimeIndex = 22 - 3
	fields := strings.Fields(string(stat[commEnd+1:]))
	if len(fields) <= startTimeIndex {
		return 0, errMalformedProcStat
	}
	ticks, err := strconv.ParseUint(fields[startTimeIndex], 10, 64)
	if err != nil {
		return 0, errMalformedProcStat
	}
	return ticks, nil
}

// startTimeFromTicks returns the time ticks clock ticks of USER_HZ after
// boot.
func startTimeFromTicks(boot time.Time, ticks uint64) (time.Time, error) {
	const tick = time.Second / userHZ
	if ticks > uint64(math.MaxInt64/int64(tick)) {
		return time.Time{}, errStartTicksOutOfRange
	}
	return boot.Add(time.Duration(ticks) * tick), nil
}

// parseBootTime returns the boot time held in the btime line of the
// content of /proc/stat.
func parseBootTime(r io.Reader) (time.Time, error) {
	// The intr line can outgrow any fixed buffer on hosts with many
	// interrupts, so lines are read in fragments and the fragments after
	// the first one of a line are skipped.
	reader := bufio.NewReader(r)
	atLineStart := true
	for {
		fragment, err := reader.ReadSlice('\n')
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			return time.Time{}, err
		}
		if atLineStart && err != bufio.ErrBufferFull {
			if value, ok := bytes.CutPrefix(fragment, []byte("btime ")); ok {
				return parseBtimeValue(value)
			}
		}
		if err == io.EOF {
			return time.Time{}, errNoBootTime
		}
		atLineStart = err != bufio.ErrBufferFull
	}
}

func parseBtimeValue(value []byte) (time.Time, error) {
	seconds, err := strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("btime in /proc/stat: %w", err)
	}
	return time.Unix(seconds, 0), nil
}
