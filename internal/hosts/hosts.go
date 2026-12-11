// Package hosts talks to the git host for pull requests. GitHub is the only
// adapter so far; a new host implements Host and adds an Adapter to Adapters.
package hosts

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Vikl5/rex-nest/internal/adapter"
	"github.com/Vikl5/rex-nest/internal/config"
)

// Host is a git host adapter.
type Host interface {
	Name() string
	// PullRequests returns your open PRs, your PRs merged in the last 60 days,
	// and the open PRs waiting for your review.
	PullRequests() ([]*PR, []ReviewRequest, error)
	// Dependencies lists the PRs or branches pr has to wait for.
	Dependencies(pr *PR, all []*PR) []Dep
	// ResolveDeps looks up the deps whose Merged is still nil and sets it.
	ResolveDeps(deps []*Dep)
	// Mentions returns "repo#123" for every PR link in an agent's screen text.
	Mentions(text string) []string
	// Check says, for the Setup view, whether the host works, such as who you're signed in as.
	Check() adapter.Check
}

// PR is a pull request. The enums follow GitHub's names, which the model reads:
// State OPEN, MERGED or CLOSED; Review APPROVED, CHANGES_REQUESTED,
// REVIEW_REQUIRED or nil; Mergeable CONFLICTING and others; CI SUCCESS,
// FAILURE, ERROR, PENDING, EXPECTED or nil. Other hosts map onto them.
type PR struct {
	Repo          string  `json:"repo"`
	Full          string  `json:"full"`
	Number        int     `json:"number"`
	Title         string  `json:"title"`
	URL           string  `json:"url"`
	State         string  `json:"state"`
	Draft         bool    `json:"draft"`
	Head          string  `json:"head"`
	Base          string  `json:"base"`
	DefaultBranch string  `json:"defaultBranch"`
	MergedAt      int64   `json:"mergedAt"`
	UpdatedAt     int64   `json:"updatedAt"`
	Body          string  `json:"body"`
	Review        *string `json:"review"`
	Mergeable     string  `json:"mergeable"`
	MergeState    string  `json:"mergeState"`
	CI            *string `json:"ci"`
	OpenThreads   int     `json:"openThreads"`
	Ticket        string  `json:"ticket"`
	Deps          []Dep   `json:"deps"`
}

// Dep is a PR this PR waits for: a numbered PR, or a branch with no PR.
type Dep struct {
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"` // 0 when the dep is a branch
	Branch string `json:"branch"` // "" when the dep is a PR
	Merged *bool  `json:"merged"` // nil while unknown
}

// ReviewRequest is an open PR waiting for your review.
type ReviewRequest struct {
	Repo         string  `json:"repo"`
	Number       int     `json:"number"`
	URL          string  `json:"url"`
	Title        string  `json:"title"`
	Author       string  `json:"author"`
	CreatedAt    int64   `json:"createdAt"`
	Draft        bool    `json:"draft"`
	Additions    int     `json:"additions"`
	Deletions    int     `json:"deletions"`
	ChangedFiles *int    `json:"changedFiles"`
	Review       *string `json:"review"`
	CI           *string `json:"ci"`
}

// Adapter describes a git host for the Setup view and makes its Host.
type Adapter struct {
	Type   string
	Label  string
	About  string
	Fields []adapter.Field
	// Matches tells worktrees on this host apart by their remote URL.
	Matches func(remote string) bool
	// New makes the Host from the `git` settings. ticketOf finds a ticket key in a PR's title or branch.
	New func(settings map[string]string, env adapter.Env, ticketOf func(string) string) Host
}

// Adapters lists the supported hosts, in the order the Setup view shows them.
var Adapters = []Adapter{GitHub}

// known names hosts without an adapter yet, so the board can say their PRs
// aren't tracked.
var known = [][2]string{{"github", "GitHub"}, {"gitlab", "GitLab"}, {"bitbucket", "Bitbucket"}}

// Find returns the adapter for a host type, or nil.
func Find(typ string) *Adapter {
	for i := range Adapters {
		if Adapters[i].Type == typ {
			return &Adapters[i]
		}
	}
	return nil
}

// Load makes the configured host. It returns nil when pull requests are off,
// and an error text when the type is unknown.
func Load(c *config.Config, env adapter.Env) (Host, string) {
	if c.Git == "" {
		return nil, ""
	}
	a := Find(c.Git)
	if a == nil {
		types := make([]string, len(Adapters))
		for i, a := range Adapters {
			types[i] = a.Type
		}
		return nil, fmt.Sprintf("unknown git host %q; supported: %s", c.Git, strings.Join(types, ", "))
	}
	return a.New(c.Section("git"), env, c.TicketOf), ""
}

// Of returns the host type of a remote URL: an adapter's type, another known
// host, or "other".
func Of(remote string) string {
	if remote == "" {
		return "other"
	}
	for _, a := range Adapters {
		if a.Matches(remote) {
			return a.Type
		}
	}
	if i := slices.IndexFunc(known, func(k [2]string) bool { return strings.Contains(remote, k[0]) }); i >= 0 {
		return known[i][0]
	}
	return "other"
}

// NameOf returns a host type's display name.
func NameOf(typ string) string {
	if a := Find(typ); a != nil {
		return a.Label
	}
	for _, k := range known {
		if k[0] == typ {
			return k[1]
		}
	}
	return typ
}
