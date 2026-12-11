package config

import (
	"os"
	"path/filepath"
	"testing"
)

// load reads a config from a fresh folder, with the given JSON laid over it.
func load(t *testing.T, json string) *Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("REX_NEST_CONFIG", json)
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTicketOf(t *testing.T) {
	any := load(t, `{}`)
	shop := load(t, `{"projects":["shop","OPS"]}`)
	cases := []struct {
		c    *Config
		in   string
		want string
	}{
		{any, "feat/SHOP-12-add-cart", "SHOP-12"},
		{any, "SHOP-12: add cart", "SHOP-12"},
		{any, "UTF-8 fix", ""},                // not a ticket prefix
		{any, "xSHOP-12", ""},                 // glued to a letter
		{any, "1SHOP-12 then OPS-3", "OPS-3"}, // the first match is glued to a digit, so the next one counts
		{any, "shop-12", ""},                  // the default pattern wants upper case
		{any, "SHOP-12345678", "SHOP-12345678"},
		{shop, "fix/shop-7-typo", "SHOP-7"},
		{shop, "ABC-1 and OPS-2", "OPS-2"},
		{shop, "workshop-3", ""},
		{any, "", ""},
	}
	for _, tc := range cases {
		if got := tc.c.TicketOf(tc.in); got != tc.want {
			t.Errorf("TicketOf(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := any.StripTicket("feat/SHOP-12-add"); got != "feat/-add" {
		t.Errorf("StripTicket = %q", got)
	}
}

func TestReadEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	content := "# a comment\n" +
		"export A='it'\\''s'\n" +
		"B=\"say \\\"hi\\\" \\$HOME \\\\ \\`x\\`\"\n" +
		"  export C=plain value  \n" +
		"not a line\n" +
		"D=''\n"
	os.WriteFile(path, []byte(content), 0o600)
	got := ReadEnvFile(path)
	want := map[string]string{"A": "it's", "B": "say \"hi\" $HOME \\ `x`", "C": "plain value", "D": ""}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(ReadEnvFile(filepath.Join(t.TempDir(), "missing"))) != 0 {
		t.Error("a missing file should read as empty")
	}
}

func TestEnvFileDoesNotOverrideEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	os.MkdirAll(filepath.Join(dir, "rex-nest"), 0o755)
	os.WriteFile(filepath.Join(dir, "rex-nest", "env"), []byte("export REX_NEST_TEST_SET='file'\nexport REX_NEST_TEST_UNSET='file'\n"), 0o600)
	t.Setenv("REX_NEST_TEST_SET", "env")
	os.Unsetenv("REX_NEST_TEST_UNSET")
	t.Cleanup(func() { os.Unsetenv("REX_NEST_TEST_UNSET") })
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := c.Getenv("REX_NEST_TEST_SET"); v != "env" {
		t.Errorf("the environment should win, got %q", v)
	}
	if v := c.Getenv("REX_NEST_TEST_UNSET"); v != "file" {
		t.Errorf("the file should fill in, got %q", v)
	}
	if _, set := os.LookupEnv("REX_NEST_TEST_UNSET"); set {
		t.Error("Load should leave the environment as it is")
	}
	c.ExportEnv()
	if v := os.Getenv("REX_NEST_TEST_SET"); v != "env" {
		t.Errorf("ExportEnv: the environment should win, got %q", v)
	}
	if v := os.Getenv("REX_NEST_TEST_UNSET"); v != "file" {
		t.Errorf("ExportEnv: the file should fill in, got %q", v)
	}
}

func TestGitSetting(t *testing.T) {
	for json, want := range map[string]string{
		`{}`:                        "github",
		`{"git":null}`:              "",
		`{"git":{"type":"none"}}`:   "",
		`{"git":{}}`:                "github",
		`{"git":{"type":"gitlab"}}`: "gitlab",
	} {
		if got := load(t, json).Git; got != want {
			t.Errorf("%s: Git = %q, want %q", json, got, want)
		}
	}
}

func TestTrackerStatusesKeepOrder(t *testing.T) {
	c := load(t, `{"tracker":{"type":"jira","url":"https://example.atlassian.net","statuses":{"Code Review":"review","Review":"test"}}}`)
	if c.Tracker == nil || c.Tracker.Type != "jira" || c.Tracker.Values["url"] != "https://example.atlassian.net" {
		t.Fatalf("tracker = %+v", c.Tracker)
	}
	if len(c.Tracker.Statuses) != 2 || c.Tracker.Statuses[0][0] != "Code Review" || c.Tracker.Statuses[1][0] != "Review" {
		t.Errorf("statuses = %v", c.Tracker.Statuses)
	}
}
