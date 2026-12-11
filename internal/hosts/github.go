package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vikl5/rex-nest/internal/adapter"
	"github.com/Vikl5/rex-nest/internal/util"
)

// node is one search result. One struct covers all three field sets; fields a
// query didn't ask for stay at their zero value.
type node struct {
	Number       int     `json:"number"`
	Title        string  `json:"title"`
	URL          string  `json:"url"`
	State        string  `json:"state"`
	IsDraft      bool    `json:"isDraft"`
	HeadRefName  string  `json:"headRefName"`
	BaseRefName  string  `json:"baseRefName"`
	MergedAt     *string `json:"mergedAt"`
	UpdatedAt    string  `json:"updatedAt"`
	Body         *string `json:"body"`
	CreatedAt    string  `json:"createdAt"`
	Additions    int     `json:"additions"`
	Deletions    int     `json:"deletions"`
	ChangedFiles *int    `json:"changedFiles"`
	Author       *struct {
		Login string `json:"login"`
	} `json:"author"`
	Repository struct {
		Name             string `json:"name"`
		NameWithOwner    string `json:"nameWithOwner"`
		DefaultBranchRef *struct {
			Name string `json:"name"`
		} `json:"defaultBranchRef"`
	} `json:"repository"`
	ReviewDecision   *string `json:"reviewDecision"`
	Mergeable        string  `json:"mergeable"`
	MergeStateStatus string  `json:"mergeStateStatus"`
	ReviewThreads    *struct {
		Nodes []struct {
			IsResolved bool `json:"isResolved"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
	Commits *struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// ci is the state of the checks on the PR's last commit, or nil.
func (n *node) ci() *string {
	if n.Commits == nil || len(n.Commits.Nodes) == 0 || n.Commits.Nodes[0].Commit.StatusCheckRollup == nil {
		return nil
	}
	return &n.Commits.Nodes[0].Commit.StatusCheckRollup.State
}

const prFields = `
  ... on PullRequest {
    number title url state isDraft headRefName baseRefName mergedAt updatedAt body
    repository { name nameWithOwner defaultBranchRef { name } }
    reviewDecision mergeable mergeStateStatus
    reviewThreads(first: 100) { nodes { isResolved } }
    commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  }`

const mergedFields = `
  ... on PullRequest {
    number title url state isDraft headRefName baseRefName mergedAt updatedAt
    repository { name nameWithOwner defaultBranchRef { name } }
  }`

const reviewFields = `
  ... on PullRequest {
    number url title createdAt isDraft additions deletions changedFiles reviewDecision
    repository { name } author { login }
    commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
  }`

// search returns every result of a GitHub search, a page at a time.
func (g github) search(ctx context.Context, q, fields string) ([]node, error) {
	query := fmt.Sprintf(`query($q: String!, $after: String) {
    s: search(query: $q, type: ISSUE, first: %d, after: $after) { pageInfo { hasNextPage endCursor } nodes { %s } }
  }`, g.page, fields)
	var nodes []node
	after := ""
	for range g.maxPages {
		args := []string{"api", "graphql", "-f", "query=" + query, "-f", "q=" + q}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		out, err := util.Run(ctx, 20*time.Second, "gh", args...)
		if err != nil && ctx.Err() == nil {
			out, err = util.Run(ctx, 20*time.Second, "gh", args...)
		}
		if err != nil {
			return nil, err
		}
		var res struct {
			Data *struct {
				S struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []*node `json:"nodes"`
				} `json:"s"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			return nil, err
		}
		if res.Data == nil {
			return nil, fmt.Errorf("no data in GitHub reply")
		}
		for _, n := range res.Data.S.Nodes {
			if n != nil && n.Number != 0 {
				nodes = append(nodes, *n)
			}
		}
		if !res.Data.S.PageInfo.HasNextPage {
			break
		}
		after = res.Data.S.PageInfo.EndCursor
	}
	return nodes, nil
}

// GitHub reads pull requests through the GitHub CLI, gh.
var GitHub = Adapter{
	Meta: adapter.Meta{
		Type:  "github",
		Label: "GitHub",
		About: "Pull requests come from the GitHub CLI (gh). Sign in once with gh auth login.",
	},
	Matches: githubRemote.MatchString,
	New: func(_ map[string]string, env adapter.Env, ticketOf func(string) string) Host {
		// GitHub returns at most 100 results per page, and search stops at 1,000.
		page, maxPages := adapter.Paging(env, 100, 10)
		return github{ticketOf: ticketOf, page: page, maxPages: maxPages}
	},
}

var githubRemote = regexp.MustCompile(`github\.com[:/]`)

type github struct {
	ticketOf       func(string) string
	page, maxPages int
}

func (github) Name() string { return "GitHub" }

func (g github) PullRequests(ctx context.Context) ([]*PR, []ReviewRequest, error) {
	since := time.Now().Add(-60 * 24 * time.Hour).UTC().Format("2006-01-02")
	queries := [3][2]string{
		{"is:pr author:@me is:open archived:false", prFields},
		{"is:pr author:@me is:merged merged:>=" + since + " sort:updated-desc", mergedFields},
		{"is:pr is:open review-requested:@me archived:false", reviewFields},
	}
	var results [3][]node
	var errs [3]error
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Go(func() { results[i], errs[i] = g.search(ctx, q[0], q[1]) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, nil, err
		}
	}

	// One PR per URL, in the order first seen; a later copy replaces the value.
	var order []string
	byURL := map[string]node{}
	for _, n := range append(results[0], results[1]...) {
		if _, seen := byURL[n.URL]; !seen {
			order = append(order, n.URL)
		}
		byURL[n.URL] = n
	}
	prs := make([]*PR, 0, len(order))
	for _, u := range order {
		p := byURL[u]
		pr := &PR{
			Repo:       p.Repository.Name,
			Full:       p.Repository.NameWithOwner,
			Number:     p.Number,
			Title:      p.Title,
			URL:        p.URL,
			State:      p.State,
			Draft:      p.IsDraft,
			Head:       p.HeadRefName,
			Base:       p.BaseRefName,
			UpdatedAt:  util.ParseTime(p.UpdatedAt),
			Body:       util.Str(p.Body),
			Review:     p.ReviewDecision,
			Mergeable:  p.Mergeable,
			MergeState: p.MergeStateStatus,
			CI:         p.ci(),
		}
		if p.Repository.DefaultBranchRef != nil {
			pr.DefaultBranch = p.Repository.DefaultBranchRef.Name
		}
		if p.MergedAt != nil {
			pr.MergedAt = util.ParseTime(*p.MergedAt)
		}
		if p.ReviewThreads != nil {
			for _, t := range p.ReviewThreads.Nodes {
				if !t.IsResolved {
					pr.OpenThreads++
				}
			}
		}
		if pr.Ticket = g.ticketOf(p.Title); pr.Ticket == "" {
			pr.Ticket = g.ticketOf(p.HeadRefName)
		}
		prs = append(prs, pr)
	}

	reviews := []ReviewRequest{}
	for _, n := range results[2] {
		r := ReviewRequest{
			Repo: n.Repository.Name, Number: n.Number, URL: n.URL, Title: n.Title,
			CreatedAt: util.ParseTime(n.CreatedAt), Draft: n.IsDraft, Review: n.ReviewDecision,
			Additions: n.Additions, Deletions: n.Deletions, ChangedFiles: n.ChangedFiles, CI: n.ci(),
		}
		if n.Author != nil {
			r.Author = n.Author.Login
		}
		reviews = append(reviews, r)
	}
	return prs, reviews, nil
}

var (
	depRE = regexp.MustCompile(`(?i)(?:depends on|depend on|requires|blocked by|merge after|after|needs)\s*:?\s*((?:(?:https://github\.com/[\w.-]+/[\w.-]+/pull/\d+|[\w.-]+/[\w.-]+#\d+|[\w.-]+#\d+|#\d+)[\s,and&]*)+)`)
	refRE = regexp.MustCompile(`https://github\.com/([\w.-]+)/([\w.-]+)/pull/(\d+)|(?:([\w.-]+)/)?([\w.-]+)?#(\d+)`)
)

// Dependencies lists the PRs and branches that pr waits for: the ones its body
// names, plus its base branch when that isn't the default branch.
func (github) Dependencies(pr *PR, all []*PR) []Dep {
	var deps []Dep
	for _, m := range depRE.FindAllStringSubmatch(pr.Body, -1) {
		for _, r := range refRE.FindAllStringSubmatch(m[1], -1) {
			repo := util.Or(r[2], r[5], pr.Repo)
			number, _ := strconv.Atoi(util.Or(r[3], r[6]))
			if repo == pr.Repo && number == pr.Number {
				continue
			}
			owner, _, _ := strings.Cut(pr.Full, "/")
			deps = append(deps, Dep{Owner: util.Or(r[1], r[4], owner), Repo: repo, Number: number})
		}
	}
	if pr.Base != "" && pr.DefaultBranch != "" && pr.Base != pr.DefaultBranch {
		if parent := find(all, func(p *PR) bool { return p.Repo == pr.Repo && p.Head == pr.Base }); parent != nil {
			deps = append(deps, Dep{Repo: parent.Repo, Number: parent.Number})
		} else {
			deps = append(deps, Dep{Repo: pr.Repo, Branch: pr.Base})
		}
	}
	seen := map[string]bool{}
	out := []Dep{}
	for _, d := range deps {
		k := d.Repo + "#" + d.Branch
		if d.Number != 0 {
			k = d.Repo + "#" + strconv.Itoa(d.Number)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		if d.Number != 0 {
			if known := find(all, func(p *PR) bool { return p.Repo == d.Repo && p.Number == d.Number }); known != nil {
				merged := known.IsMerged()
				d.Merged = &merged
			}
		}
		out = append(out, d)
	}
	return out
}

func find(prs []*PR, ok func(*PR) bool) *PR {
	for _, p := range prs {
		if ok(p) {
			return p
		}
	}
	return nil
}

// ResolveDeps asks GitHub whether each dep is merged.
func (github) ResolveDeps(ctx context.Context, deps []*Dep) {
	util.Limit(deps, 6, func(d *Dep) struct{} {
		out, err := util.Run(ctx, 8*time.Second, "gh", "pr", "view", strconv.Itoa(d.Number), "-R", d.Owner+"/"+d.Repo, "--json", "state")
		if err != nil {
			return struct{}{}
		}
		var res struct {
			State string `json:"state"`
		}
		if json.Unmarshal([]byte(out), &res) == nil {
			merged := res.State == "MERGED"
			d.Merged = &merged
		}
		return struct{}{}
	})
}

var mentionRE = regexp.MustCompile(`github\.com/[\w.-]+/([\w.-]+)/pull/(\d+)`)

func (github) Mentions(text string) []string {
	out := []string{}
	for _, m := range mentionRE.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1]+"#"+m[2])
	}
	return out
}

func (github) Check(ctx context.Context) adapter.Check {
	out, err := util.Run(ctx, 10*time.Second, "gh", "api", "user", "--jq", ".login")
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return adapter.Check{Status: adapter.Bad, Text: "gh not installed"}
	case err != nil:
		return adapter.Check{Status: adapter.Bad, Text: "run gh auth login"}
	}
	return adapter.Check{Status: adapter.OK, Text: "signed in as " + strings.TrimSpace(out)}
}
