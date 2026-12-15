// Package popup builds the shell command that opens the lesson reader. The
// launcher's key binding and the engine's automatic intro both use it, so it
// lives in a package that neither of them depends on.
package popup

import "strings"

// Command returns the shell command line that runs the lesson reader of the
// tutorial server on socket, for the shell-command argument of display-popup.
func Command(exe, socket string) string {
	return ShellQuote(exe) + " read --socket " + ShellQuote(socket)
}

// ShellQuote quotes s as one word for a POSIX shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
