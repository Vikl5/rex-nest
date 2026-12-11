// Package rexnest holds the files the binary carries inside it, so it runs
// without the repository next to it.
package rexnest

import _ "embed"

// AgentsLua is the `rex do` script that lists agent sessions as JSON.
//
//go:embed agents.lua
var AgentsLua string

// DemoJSON is the made-up data behind --demo.
//
//go:embed assets/demo.json
var DemoJSON []byte
