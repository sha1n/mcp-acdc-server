// Package procargs decodes the kern.procargs2 sysctl buffer of macOS.
package procargs

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// ErrMalformed reports a buffer that is not a valid kern.procargs2 buffer.
var ErrMalformed = errors.New("malformed kern.procargs2")

// Parse returns the argument vector held in a kern.procargs2 buffer: argc
// as a native int32, the executable path and the NULs that pad it, then
// argc NUL-terminated arguments followed by the environment.
func Parse(buf []byte) ([]string, error) {
	if len(buf) < 4 {
		return nil, ErrMalformed
	}
	argc := int(int32(binary.NativeEndian.Uint32(buf)))
	execPathEnd := bytes.IndexByte(buf[4:], 0)
	if argc < 1 || execPathEnd < 0 {
		return nil, ErrMalformed
	}
	rest := bytes.TrimLeft(buf[4+execPathEnd:], "\x00")
	// Each argument takes at least its NUL, so a larger argc is malformed,
	// and checking it first bounds the allocation below.
	if argc > len(rest) {
		return nil, ErrMalformed
	}
	args := make([]string, 0, argc)
	for range argc {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil, ErrMalformed
		}
		args = append(args, string(rest[:end]))
		rest = rest[end+1:]
	}
	return args, nil
}
