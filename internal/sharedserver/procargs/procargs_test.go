package procargs

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// procArgs2 builds a kern.procargs2 buffer: argc as a native int32, the
// executable path, the NULs that pad it, then the NUL-terminated arguments
// and environment.
func procArgs2(argc int32, execPath string, padding int, strs ...string) []byte {
	buf := binary.NativeEndian.AppendUint32(nil, uint32(argc))
	buf = append(buf, execPath...)
	buf = append(buf, make([]byte, 1+padding)...)
	for _, s := range strs {
		buf = append(buf, s...)
		buf = append(buf, 0)
	}
	return buf
}

func TestParse_ReadsTheArgumentVector(t *testing.T) {
	tests := []struct {
		name string
		buf  []byte
		want []string
	}{
		{
			name: "arguments then environment",
			buf:  procArgs2(3, "/usr/local/bin/acdc-mcp", 5, "acdc-mcp", "--content-dir", "/srv/docs", "HOME=/home/u", "PATH=/bin"),
			want: []string{"acdc-mcp", "--content-dir", "/srv/docs"},
		},
		{
			name: "no padding",
			buf:  procArgs2(2, "/bin/sh", 0, "sh", "--content-dir=/a"),
			want: []string{"sh", "--content-dir=/a"},
		},
		{
			name: "an empty argument",
			buf:  procArgs2(3, "/bin/sh", 2, "sh", "", "x"),
			want: []string{"sh", "", "x"},
		},
		{
			name: "an argument with spaces",
			buf:  procArgs2(2, "/bin/sh", 1, "sh", "/srv/my docs"),
			want: []string{"sh", "/srv/my docs"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.buf)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParse_RejectsAMalformedBuffer(t *testing.T) {
	tests := []struct {
		name string
		buf  []byte
	}{
		{name: "empty", buf: nil},
		{name: "shorter than argc", buf: []byte{1, 0}},
		{name: "zero argc", buf: procArgs2(0, "/bin/sh", 1)},
		{name: "negative argc", buf: procArgs2(-1, "/bin/sh", 1, "sh")},
		{name: "unterminated executable path", buf: append(binary.NativeEndian.AppendUint32(nil, 1), "/bin/sh"...)},
		{name: "fewer arguments than argc", buf: procArgs2(3, "/bin/sh", 1, "sh", "-c")},
		{name: "unterminated argument", buf: append(procArgs2(2, "/bin/sh", 1, "sh"), "--content-dir"...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.buf)

			assert.Error(t, err)
		})
	}
}

// Each argument takes at least its NUL, so an argc beyond the buffer length
// cannot be honest. The argc is moderate so that a Parse that trusts it
// allocates about 16 MiB, not gigabytes.
func TestParse_RejectsAnArgcBeyondTheBufferBeforeAllocating(t *testing.T) {
	const argc = 1 << 20
	buf := procArgs2(argc, "/bin/sh", 1, "sh")
	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	_, err := Parse(buf)
	runtime.ReadMemStats(&after)

	require.Error(t, err)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(argc), "bytes allocated for an argc of %d", argc)
}
