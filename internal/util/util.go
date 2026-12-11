// Package util holds small helpers: running commands, bounded concurrency, text.
package util

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Run runs a command and returns its stdout. The command is killed when ctx
// ends or after timeout.
func Run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// RunInput runs a command with input on its stdin and returns its stdout.
func RunInput(ctx context.Context, timeout time.Duration, input, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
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
func Git(ctx context.Context, dir string, args ...string) (out string, ok bool) {
	s, err := Run(ctx, 5*time.Second, "git", append([]string{"-C", dir}, args...)...)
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

// UpperFirst upper-cases the first letter of s.
func UpperFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// Str reads an optional string, treating nil as "".
func Str(p *string) string { return StrOr(p, "") }

// StrOr reads an optional string, or returns fallback when it is nil.
func StrOr(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}

// Plural counts a word: "1 repo", "2 repos".
func Plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Filter returns the items ok accepts, never nil.
func Filter[T any](xs []T, ok func(T) bool) []T {
	out := []T{}
	for _, x := range xs {
		if ok(x) {
			out = append(out, x)
		}
	}
	return out
}

// First returns the first item ok accepts.
func First[T any](xs []T, ok func(T) bool) (T, bool) {
	for _, x := range xs {
		if ok(x) {
			return x, true
		}
	}
	var zero T
	return zero, false
}

// BoolInt is 1 for true and 0 for false, for sorting.
func BoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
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
