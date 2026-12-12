//go:build !unix

package sharedserver

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("shared server requires a Unix platform")

func Run(context.Context, Config) error {
	return errUnsupported
}

func ProbeServers(context.Context, string) ([]Probe, error) {
	return nil, errUnsupported
}

func BrowseByPID(context.Context, string, int, int) (ReadyLine, error) {
	return ReadyLine{}, errUnsupported
}
