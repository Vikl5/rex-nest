package sources

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/util"
)

// Worktree is a git worktree in the worktrees folder.
type Worktree struct {
	Repo       string `json:"repo"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	Ticket     string `json:"ticket"`
	Host       string `json:"host"` // a host type such as github, or other
	LastCommit int64  `json:"lastCommit"`
	Touched    int64  `json:"touched"`
	Dirty      int    `json:"dirty"`
	Unpushed   *int   `json:"unpushed"` // nil when the branch has no upstream
}

// LoadWorktrees reads every <root>/<repo>/<branch> folder.
func LoadWorktrees(ctx context.Context, c *config.Config) []*Worktree {
	if c.WTRoot == "" {
		return []*Worktree{}
	}
	type dir struct{ repo, path string }
	var dirs []dir
	repos, _ := os.ReadDir(c.WTRoot)
	for _, repo := range repos {
		subs, _ := os.ReadDir(filepath.Join(c.WTRoot, repo.Name()))
		for _, sub := range subs {
			dirs = append(dirs, dir{repo.Name(), filepath.Join(c.WTRoot, repo.Name(), sub.Name())})
		}
	}
	rows := util.Limit(dirs, 16, func(d dir) *Worktree {
		branch, ok := util.Git(ctx, d.path, "rev-parse", "--abbrev-ref", "HEAD")
		if !ok || branch == "" || branch == "HEAD" {
			return nil
		}
		var last, remote, dirty, ahead string
		var aheadOK bool
		var wg sync.WaitGroup
		wg.Go(func() { last, _ = util.Git(ctx, d.path, "log", "-1", "--format=%ct") })
		wg.Go(func() { remote, _ = util.Git(ctx, d.path, "remote", "get-url", "origin") })
		wg.Go(func() { dirty, _ = util.Git(ctx, d.path, "status", "--porcelain") })
		wg.Go(func() { ahead, aheadOK = util.Git(ctx, d.path, "rev-list", "--count", "@{upstream}..HEAD") })
		wg.Wait()

		w := &Worktree{Repo: d.repo, Path: d.path, Branch: branch, Ticket: c.TicketOf(branch), Host: hosts.Of(remote)}
		secs, _ := strconv.ParseInt(last, 10, 64)
		w.LastCommit = secs * 1000
		w.Touched = w.LastCommit
		if w.Touched == 0 {
			if info, err := os.Stat(d.path); err == nil {
				w.Touched = info.ModTime().UnixMilli()
			}
		}
		if dirty != "" {
			w.Dirty = len(strings.Split(dirty, "\n"))
		}
		if aheadOK {
			n, _ := strconv.Atoi(ahead)
			w.Unpushed = &n
		}
		return w
	})
	out := []*Worktree{}
	for _, w := range rows {
		if w != nil {
			out = append(out, w)
		}
	}
	return out
}
