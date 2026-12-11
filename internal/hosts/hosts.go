// Package hosts talks to the git host for pull requests. GitHub is the only
// adapter so far; a new host implements Host and adds an Adapter to Adapters.
package hosts

import (
	"context"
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
	PullRequests(ctx context.Context) ([]*PR, []ReviewRequest, error)
	// Dependencies lists the PRs or branches pr has to wait for.
	Dependencies(pr *PR, all []*PR) []Dep
	// ResolveDeps looks up the deps whose Merged is still nil and sets it.
	ResolveDeps(ctx context.Context, deps []*Dep)
	// Mentions returns "repo#123" for every PR link in an agent's screen text.
	Mentions(text string) []string
	// Check says, for the Setup view, whether the host works, such as who you're signed in as.
	Check(ctx context.Context) adapter.Check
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

// Ref names the PR as "repo #123".
func (p *PR) Ref() string { return fmt.Sprintf("%s #%d", p.Repo, p.Number) }

// IsOpen reports whether the PR is open.
func (p *PR) IsOpen() bool { return p.State == "OPEN" }

// IsMerged reports whether the PR is merged.
func (p *PR) IsMerged() bool { return p.State == "MERGED" }

// Dep is a PR this PR waits for: a numbered PR, or a branch with no PR.
type Dep struct {
	Owner  string `json:"owner"`
	Repo   string `json:"repo"`
	Number int    `json:"number"` // 0 when the dep is a branch
	Branch string `json:"branch"` // "" when the dep is a PR
	Merged *bool  `json:"merged"` // nil while unknown
}

// Name is "repo #123" for a PR, or the branch name.
func (d Dep) Name() string {
	if d.Number != 0 {
		return fmt.Sprintf("%s #%d", d.Repo, d.Number)
	}
	return d.Branch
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
	adapter.Meta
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
func Find(typ string) *Adapter { return adapter.Find(Adapters, typ) }

// Load makes the configured host. It returns nil and no error when pull
// requests are off, and an error when the type is unknown.
func Load(c *config.Config, env adapter.Env) (Host, error) {
	if c.Git == "" {
		return nil, nil
	}
	a := Find(c.Git)
	if a == nil {
		return nil, adapter.Unknown("git host", c.Git, Adapters)
	}
	return a.New(c.Section("git"), env, c.TicketOf), nil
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

// Unsupported reports whether typ is a known git host with no adapter yet,
// such as gitlab or bitbucket.
func Unsupported(typ string) bool {
	return Find(typ) == nil && slices.ContainsFunc(known, func(k [2]string) bool { return k[0] == typ })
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
