// Package adapter holds what git host and issue tracker adapters share with
// the Setup view: the fields a user fills in and the result of checking them.
package adapter

import (
	"fmt"
	"strings"
)

// Field is one setting an adapter needs, as the Setup view shows it.
type Field struct {
	Key         string
	Label       string
	Placeholder string
	Help        string
	Env         bool // kept in the env file, not in config.json
	Secret      bool // shown as dots
}

// Status is how a check went.
type Status int

const (
	Info    Status = iota // neither good nor bad, such as "off"
	Pending               // still running
	OK
	Bad
)

// Check is the result of checking an adapter's settings.
type Check struct {
	Status   Status
	Text     string
	Projects []string // project keys the tracker knows, most recently updated first
}

// Env looks up an environment variable.
type Env func(key string) string

// Paging returns the page size and the most pages to read for a search: page
// and pages, or with REX_NEST_PAGE set, that page size and room for many
// pages, so tests can force paging.
func Paging(env Env, page, pages int) (size, most int) {
	var n int
	fmt.Sscan(env("REX_NEST_PAGE"), &n)
	if n > 0 {
		return n, 1000
	}
	return page, pages
}

// Meta is what the Setup view shows about an adapter. Host and tracker
// adapters embed it.
type Meta struct {
	Type   string
	Label  string
	About  string
	Fields []Field
}

func (m Meta) meta() Meta { return m }

// described is any adapter that embeds Meta.
type described interface{ meta() Meta }

// Find returns the adapter in list with the type typ, or nil.
func Find[T described](list []T, typ string) *T {
	for i := range list {
		if list[i].meta().Type == typ {
			return &list[i]
		}
	}
	return nil
}

// Metas returns what the Setup view shows about each adapter in list.
func Metas[T described](list []T) []Meta {
	out := make([]Meta, len(list))
	for i, a := range list {
		out[i] = a.meta()
	}
	return out
}

// Unknown is the error for a configured type that no adapter in list has.
func Unknown[T described](what, typ string, list []T) error {
	types := make([]string, len(list))
	for i, a := range list {
		types[i] = a.meta().Type
	}
	return fmt.Errorf("unknown %s %q; supported: %s", what, typ, strings.Join(types, ", "))
}
