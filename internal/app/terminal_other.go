//go:build !unix

package app

import "os"

// terminalWidth reports no terminal: list fails earlier on a platform
// without shared servers, so nothing is ever spelled for one here.
func terminalWidth(*os.File) (width int, isTerminal bool) {
	return 0, false
}
