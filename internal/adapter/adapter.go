// Package adapter holds what git host and issue tracker adapters share with
// the Setup view: the fields a user fills in and the result of checking them.
package adapter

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
