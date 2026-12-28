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

type Client struct {
	Socket string
}

// Run executes tmux without a shell.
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

func (c Client) Display(target, format string) (string, error) {
	return c.Run("display-message", "-p", "-t", target, format)
}

func (c Client) SetGlobalOption(name, value string) error {
	_, err := c.Run("set-option", "-g", name, value)
	return err
}

func (c Client) UnsetGlobalOption(name string) error {
	_, err := c.Run("set-option", "-gu", name)
	return err
}

// The bool reports whether it is set.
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

func (c Client) HasSession(name string) bool {
	_, err := c.Run("has-session", "-t", "="+name)
	return err == nil
}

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
