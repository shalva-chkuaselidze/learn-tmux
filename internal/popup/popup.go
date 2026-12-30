// Package popup builds the shell command that opens the lesson reader. The
// launcher's key binding and the engine's automatic intro both use it, so it
// lives in a package that neither of them depends on.
package popup

import "strings"

func Command(exe, socket string) string {
	return ShellQuote(exe) + " read --socket " + ShellQuote(socket)
}

// MenuCommand opens the reader in its menu instead of the lesson.
func MenuCommand(exe, socket string) string {
	return Command(exe, socket) + " --menu"
}

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
