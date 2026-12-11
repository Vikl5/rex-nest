package hosts

import "testing"

func TestDependencies(t *testing.T) {
	g := github{}
	base := &PR{Repo: "shop", Full: "acme/shop", Number: 3, Head: "feat/base", State: "MERGED"}
	pr := &PR{
		Repo: "shop", Full: "acme/shop", Number: 5, Base: "feat/base", DefaultBranch: "main",
		Body: "Depends on #3 and api#12.\nBlocked by https://github.com/other/ui/pull/7, needs #5",
	}
	deps := g.Dependencies(pr, []*PR{base, pr})
	want := []Dep{
		{Owner: "acme", Repo: "shop", Number: 3},
		{Owner: "acme", Repo: "api", Number: 12},
		{Owner: "other", Repo: "ui", Number: 7},
	}
	if len(deps) != len(want) {
		t.Fatalf("deps = %+v", deps)
	}
	for i, d := range deps {
		if d.Owner != want[i].Owner || d.Repo != want[i].Repo || d.Number != want[i].Number || d.Branch != "" {
			t.Errorf("dep %d = %+v, want %+v", i, d, want[i])
		}
	}
	// #3 is a PR we know and it's merged; the others are unknown until ResolveDeps.
	if deps[0].Merged == nil || !*deps[0].Merged || deps[1].Merged != nil {
		t.Errorf("merged = %v, %v", deps[0].Merged, deps[1].Merged)
	}

	stacked := &PR{Repo: "shop", Full: "acme/shop", Number: 8, Base: "feat/other", DefaultBranch: "main"}
	if d := g.Dependencies(stacked, []*PR{stacked}); len(d) != 1 || d[0].Branch != "feat/other" || d[0].Number != 0 {
		t.Errorf("a base branch with no PR should be a branch dep, got %+v", d)
	}
}

func TestOf(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:acme/shop.git":          "github",
		"https://github.com/acme/shop":          "github",
		"git@bitbucket.org:acme/shop.git":       "bitbucket",
		"https://gitlab.example.com/acme/shop":  "gitlab",
		"https://git.example.com/acme/shop.git": "other",
		"":                                      "other",
	} {
		if got := Of(remote); got != want {
			t.Errorf("Of(%q) = %q, want %q", remote, got, want)
		}
	}
	if NameOf("gitlab") != "GitLab" || NameOf("github") != "GitHub" || NameOf("x") != "x" {
		t.Error("NameOf")
	}
}

func TestMentions(t *testing.T) {
	got := github{}.Mentions("see https://github.com/acme/shop/pull/12 and github.com/acme/api/pull/3")
	if len(got) != 2 || got[0] != "shop#12" || got[1] != "api#3" {
		t.Errorf("Mentions = %v", got)
	}
}
