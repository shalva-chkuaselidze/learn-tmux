// Package tmux is a thin client for the tmux command line.
package tmux

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Client runs tmux commands against one server, selected by socket name.
type Client struct {
	Socket string
}

// Run executes `tmux -L <Socket> <args...>` without a shell and returns stdout
// with the trailing newline trimmed. The error includes stderr.
func (c Client) Run(args ...string) (string, error) {
	full := append([]string{"-L", c.Socket}, args...)
	cmd := exec.Command("tmux", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

// Display evaluates a format string in the context of target.
func (c Client) Display(target, format string) (string, error) {
	return c.Run("display-message", "-p", "-t", target, format)
}

// SetGlobalOption sets a global (server or session) option.
func (c Client) SetGlobalOption(name, value string) error {
	_, err := c.Run("set-option", "-g", name, value)
	return err
}

// UnsetGlobalOption removes a global option.
func (c Client) UnsetGlobalOption(name string) error {
	_, err := c.Run("set-option", "-gu", name)
	return err
}

// GlobalOption reads a global option. The bool reports whether it is set.
func (c Client) GlobalOption(name string) (string, bool, error) {
	out, err := c.Run("show-options", "-gqv", name)
	if err != nil {
		return "", false, err
	}
	if out == "" {
		return "", false, nil
	}
	return out, true, nil
}

// HasSession reports whether a session with this name exists.
func (c Client) HasSession(name string) bool {
	_, err := c.Run("has-session", "-t", "="+name)
	return err == nil
}

// ServerGone reports whether err means the tmux server is not running.
func ServerGone(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "no server running") ||
		strings.Contains(msg, "error connecting to") ||
		strings.Contains(msg, "server exited unexpectedly") ||
		strings.Contains(msg, "lost server")
}

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)`)

// ParseVersion extracts major and minor from `tmux -V` output such as
// "tmux 3.4", "tmux 3.3a" or "tmux next-3.5".
func ParseVersion(s string) (major, minor int, err error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, fmt.Errorf("cannot parse tmux version from %q", s)
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, nil
}

// Version runs `tmux -V` and parses the result.
func Version() (major, minor int, err error) {
	out, err := exec.Command("tmux", "-V").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return 0, 0, fmt.Errorf("tmux -V: %w: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return 0, 0, fmt.Errorf("tmux -V: %w", err)
	}
	return ParseVersion(strings.TrimSpace(string(out)))
}
