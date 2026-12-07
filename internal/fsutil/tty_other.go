//go:build !darwin

package fsutil

func isInteractiveTerminal() bool {
	return false
}
