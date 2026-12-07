//go:build darwin

package fsutil

import (
	"os"

	"golang.org/x/sys/unix"
)

func isInteractiveTerminal() bool {
	if os.Getenv("CI") != "" || os.Getenv("MACDISK_NO_FINDER_AUTH") != "" {
		return false
	}
	return isTermFile(os.Stdin) || isTermFile(os.Stdout)
}

func isTermFile(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}
