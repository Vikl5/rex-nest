package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSave(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "rex-nest"))
	os.MkdirAll(p.Dir, 0o755)
	os.WriteFile(p.Config, []byte(`{"jira":{"url":"https://example.atlassian.net","statuses":{"QA":"test"}},"projects":["SHOP"],"refresh":45,"extra":{"a":[1,2]}}`), 0o644)
	os.WriteFile(p.Env, []byte("# mine\nexport KEEP=1\nexport JIRA_EMAIL=old@example.com\n"), 0o644)

	// The tracker the Setup view builds from the old jira key: its values first, then the new ones.
	tracker := Merge(json.RawMessage(`{"url":"https://example.atlassian.net","statuses":{"QA":"test"}}`),
		[][2]string{{"type", "jira"}, {"url", "https://example.atlassian.net"}})
	err := Save(p, Change{
		Set:   []Setting{{"git", map[string]string{"type": "github"}}, {"tracker", tracker}, {"view", "board"}, {"refresh", 30.0}},
		Unset: []string{"jira", "projects"},
		Env:   [][2]string{{"JIRA_EMAIL", ""}, {"JIRA_API_TOKEN", "to'ken"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := `{
  "refresh": 30,
  "extra": {
    "a": [
      1,
      2
    ]
  },
  "git": {
    "type": "github"
  },
  "tracker": {
    "url": "https://example.atlassian.net",
    "statuses": {
      "QA": "test"
    },
    "type": "jira"
  },
  "view": "board"
}
`
	if got, _ := os.ReadFile(p.Config); string(got) != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", got, want)
	}
	wantEnv := "# mine\nexport KEEP=1\nexport JIRA_API_TOKEN='to'\\''ken'\n"
	if got, _ := os.ReadFile(p.Env); string(got) != wantEnv {
		t.Errorf("env:\n%q\nwant:\n%q", got, wantEnv)
	}
	if info, _ := os.Stat(p.Env); info.Mode().Perm() != 0o600 {
		t.Errorf("env mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestSaveNewFiles(t *testing.T) {
	p := PathsIn(filepath.Join(t.TempDir(), "new", "rex-nest"))
	if err := Save(p, Change{Set: []Setting{{"projects", []string{"SHOP"}}}, Env: [][2]string{{"JIRA_EMAIL", "ada@example.com"}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p.Config); string(got) != "{\n  \"projects\": [\n    \"SHOP\"\n  ]\n}\n" {
		t.Errorf("config.json = %q", got)
	}
	if got, _ := os.ReadFile(p.Env); string(got) != envHeader+"\nexport JIRA_EMAIL='ada@example.com'\n" {
		t.Errorf("env = %q", got)
	}
}

func TestSaveWithoutEnvLeavesEnvFileAlone(t *testing.T) {
	p := PathsIn(t.TempDir())
	if err := Save(p, Change{Unset: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.Env); !os.IsNotExist(err) {
		t.Error("an env file was written with nothing to put in it")
	}
	if got, _ := os.ReadFile(p.Config); string(got) != "{}\n" {
		t.Errorf("config.json = %q", got)
	}
}

func TestMergeDropsEmptyStrings(t *testing.T) {
	got := Merge(json.RawMessage(`{"type":"jira","url":"https://old.example","note":""}`), [][2]string{{"type", "jira"}, {"url", ""}})
	if string(got) != `{"type":"jira"}` {
		t.Errorf("Merge = %s", got)
	}
	if got := Merge(nil, [][2]string{{"type", "github"}}); string(got) != `{"type":"github"}` {
		t.Errorf("Merge(nil) = %s", got)
	}
}
