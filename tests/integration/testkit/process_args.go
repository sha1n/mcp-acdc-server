//go:build unix

package testkit

// ProcessArgs returns the argument vector of the live process pid, argv[0]
// included. It is supported on Linux and macOS.
func ProcessArgs(pid int) ([]string, error) {
	return processArgs(pid)
}
