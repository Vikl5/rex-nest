// Package util holds small helpers: running commands, bounded concurrency, text.
package util

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Vikl5/rex-nest/internal/config"
)

// Run runs a command and returns its stdout.
func Run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// RunInput runs a command with input on its stdin and returns its stdout.
func RunInput(timeout time.Duration, input, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	return string(out), err
}

// ErrLine is the first line of a failed command's stderr, or of the error.
func ErrLine(err error) string {
	msg := err.Error()
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		msg = string(ee.Stderr)
	}
	first, _, _ := strings.Cut(msg, "\n")
	return first
}

// Git runs git in dir and returns its trimmed output; ok is false when git fails.
func Git(dir string, args ...string) (out string, ok bool) {
	s, err := Run(5*time.Second, "git", append([]string{"-C", dir}, args...)...)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(s), true
}

// Limit calls fn on every item, at most n at a time, and keeps the order.
func Limit[T, R any](items []T, n int, fn func(T) R) []R {
	out := make([]R, len(items))
	sem := make(chan struct{}, n)
	var wg sync.WaitGroup
	for i, item := range items {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			out[i] = fn(item)
		})
	}
	wg.Wait()
	return out
}

var (
	branchPrefix = regexp.MustCompile(`^\w+/`)
	dashes       = regexp.MustCompile(`[-_]+`)
)

// Humanize turns "feat/SHOP-12-add-cart" into "Add cart".
func Humanize(c *config.Config, branch string) string {
	s := branchPrefix.ReplaceAllString(branch, "")
	s = c.StripTicket(s)
	s = strings.TrimSpace(dashes.ReplaceAllString(s, " "))
	return UpperFirst(s)
}

// UpperFirst upper-cases the first letter of s.
func UpperFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// Str reads an optional string, treating nil as "".
func Str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ParseTime reads an RFC 3339 time as milliseconds since 1970, or 0.
func ParseTime(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// Or returns the first string that isn't empty.
func Or(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// WriteAtomic writes b to a temporary file next to path and renames it over
// path, so readers see the old file or the new one, never a partial write. It
// creates path's folder if needed.
func WriteAtomic(path string, b []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, b, perm); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
