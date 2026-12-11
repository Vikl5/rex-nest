// Package config reads the flags, the config file and the ticket-key rules.
package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Vikl5/rex-nest/internal/jsonobj"
)

const (
	Day           int64 = 86_400_000
	StaleWorktree       = 7 * Day
	StaleAgent          = 3 * Day
	RecentMerge         = 3 * Day
)

// Tracker holds the issue tracker settings from the config.
type Tracker struct {
	Type     string
	Values   map[string]string // the string settings, such as url
	Statuses [][2]string       // status name to phase, in the order the config lists them
}

// Config is everything rex-nest reads at start: the flags, the config file,
// the env file and the rules for finding ticket keys.
type Config struct {
	Args      []string
	ShowAll   bool
	JSON      bool
	Board     bool
	Demo      bool
	Setup     bool // open the board on its Setup view
	Watch     bool
	WatchSecs int
	Filter    string // one ticket key, upper-case, or ""

	Dir       string // the config folder
	File      string // config.json
	EnvFile   string // secrets as `export KEY='value'` lines
	CacheDir  string
	HasConfig bool // a config file exists, or REX_NEST_CONFIG is set

	// Raw is config.json with REX_NEST_CONFIG laid over it, key by key.
	Raw map[string]json.RawMessage

	fileEnv map[string]string // the env file's variables

	Projects []string
	WTRoot   string // "" when worktrees are off
	Git      string // the git host type, or "" when pull requests are off
	Tracker  *Tracker
	View     string // the board's first view
	Refresh  int    // seconds between refreshes

	ticketRE *regexp.Regexp
}

var notTickets = map[string]bool{"UTF": true, "SHA": true, "ISO": true, "RFC": true, "HTTP": true, "TLS": true, "SSL": true, "CVE": true, "GPT": true, "MD": true, "ES": true, "IPV": true}

var filterRE = regexp.MustCompile(`^[A-Za-z]+-\d+$`)

// Dirs returns the config folder and the cache folder.
func Dirs() (config, cache string) {
	home, _ := os.UserHomeDir()
	config = os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	cache = os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		cache = filepath.Join(home, ".cache")
	}
	return filepath.Join(config, "rex-nest"), filepath.Join(cache, "rex-nest")
}

// Expand replaces a leading ~ with the home folder.
func Expand(p string) string {
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[1:])
	}
	return p
}

// Tilde shortens a path in the home folder to ~/….
func Tilde(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home || strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// ReadJSON reads a JSON object from a file, or returns an empty one.
func ReadJSON(path string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &out) != nil || out == nil {
			out = map[string]json.RawMessage{}
		}
	}
	return out
}

var (
	envLine     = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_]\w*)=(.*)$`)
	dquoteEscRE = regexp.MustCompile("\\\\([\"\\\\$`])")
)

// ReadEnvFile reads `KEY=value` lines, with or without `export`. Values may be
// in single quotes (with '\” for a quote) or double quotes (with \", \\, \$
// and \` escapes). Other lines are skipped.
func ReadEnvFile(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		m := envLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		v := strings.TrimSpace(m[2])
		switch {
		case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = strings.ReplaceAll(v[1:len(v)-1], `'\''`, "'")
		case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
			v = dquoteEscRE.ReplaceAllString(v[1:len(v)-1], "$1")
		}
		out[m[1]] = v
	}
	return out
}

// Getenv looks up an environment variable, or the env file's value when the
// environment doesn't set it.
func (c *Config) Getenv(key string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return c.fileEnv[key]
}

// ExportEnv sets the env file's variables in the process environment, unless
// already set there, so the commands rex-nest runs, such as gh, see them too.
func (c *Config) ExportEnv() {
	for k, v := range c.fileEnv {
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
}

// Load reads the flags in args, the env file and the config file, with
// REX_NEST_CONFIG laid over it. It leaves the process environment as it is;
// see ExportEnv.
func Load(args []string) (*Config, error) {
	c := &Config{Args: args, WatchSecs: 60}
	flags := map[string]*bool{"--all": &c.ShowAll, "-a": &c.ShowAll, "--json": &c.JSON, "--board": &c.Board, "-b": &c.Board,
		"--demo": &c.Demo, "--setup": &c.Setup, "--watch": &c.Watch, "-w": &c.Watch}
	for i, a := range args {
		if f := flags[a]; f != nil {
			// --watch takes an optional number of seconds.
			if f == &c.Watch && !c.Watch && i+1 < len(args) {
				if n, err := strconv.ParseFloat(args[i+1], 64); err == nil && n > 0 {
					c.WatchSecs = int(n)
				}
			}
			*f = true
		}
	}
	if i := slices.IndexFunc(args, filterRE.MatchString); i >= 0 {
		c.Filter = strings.ToUpper(args[i])
	}

	c.Dir, c.CacheDir = Dirs()
	c.File = filepath.Join(c.Dir, "config.json")
	c.EnvFile = filepath.Join(c.Dir, "env")
	c.fileEnv = ReadEnvFile(c.EnvFile)
	_, err := os.Stat(c.File)
	c.HasConfig = err == nil || c.Getenv("REX_NEST_CONFIG") != ""

	raw := ReadJSON(c.File)
	if env := c.Getenv("REX_NEST_CONFIG"); env != "" {
		var over map[string]json.RawMessage
		if err := json.Unmarshal([]byte(env), &over); err != nil {
			return nil, fmt.Errorf("REX_NEST_CONFIG: %w", err)
		}
		maps.Copy(raw, over)
	}
	c.Raw = raw
	present := func(k string) bool { v, ok := raw[k]; return ok && string(v) != "null" }

	// git: absent means GitHub; null or { "type": "none" } turns pull requests off.
	c.Git = "github"
	if v, ok := raw["git"]; ok {
		var g struct {
			Type *string `json:"type"`
		}
		switch {
		case string(v) == "null":
			c.Git = ""
		case json.Unmarshal(v, &g) == nil && g.Type != nil:
			c.Git = *g.Type
		}
		if c.Git == "none" {
			c.Git = ""
		}
	}

	// projects: a list or a comma-separated string.
	var projects any = c.Getenv("REX_NEST_PROJECTS")
	if present("projects") {
		_ = json.Unmarshal(raw["projects"], &projects)
	}
	c.Projects = ParseList(projects)

	wt := c.Getenv("REX_NEST_WORKTREES")
	if present("worktrees") {
		_ = json.Unmarshal(raw["worktrees"], &wt)
	}
	c.WTRoot = Expand(wt)

	_ = json.Unmarshal(raw["view"], &c.View)
	var refresh float64
	if json.Unmarshal(raw["refresh"], &refresh) == nil && refresh > 0 {
		c.Refresh = int(refresh)
	} else {
		c.Refresh = 30
	}

	if c.Tracker, err = trackerSettings(raw, present, c.Getenv); err != nil {
		return nil, err
	}

	if len(c.Projects) > 0 {
		c.ticketRE = regexp.MustCompile(`(?i)(` + strings.Join(c.Projects, "|") + `)-(\d+)`)
	} else {
		// \d+ is greedy, so a key never stops before a digit.
		c.ticketRE = regexp.MustCompile(`([A-Z][A-Z0-9]{1,9})-(\d+)`)
	}
	return c, nil
}

// ParseList reads a list of keys, given as a JSON list or a comma-separated
// string, and upper-cases them.
func ParseList(v any) []string {
	var parts []string
	switch x := v.(type) {
	case []any:
		for _, p := range x {
			parts = append(parts, fmt.Sprint(p))
		}
	case string:
		parts = strings.Split(x, ",")
	case nil:
	default:
		parts = strings.Split(fmt.Sprint(x), ",")
	}
	out := []string{}
	for _, p := range parts {
		if p = strings.ToUpper(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// trackerSettings reads `tracker`, or the older `jira` key, which also turns on
// when JIRA_BASE_URL is set.
func trackerSettings(raw map[string]json.RawMessage, present func(string) bool, getenv func(string) string) (*Tracker, error) {
	var src json.RawMessage
	t := &Tracker{Values: map[string]string{}}
	switch {
	case present("tracker"):
		src = raw["tracker"]
	case present("jira") || getenv("JIRA_BASE_URL") != "":
		t.Type = "jira"
		src = raw["jira"]
	default:
		return nil, nil
	}
	if len(src) == 0 || string(src) == "null" {
		return t, nil
	}
	var s map[string]json.RawMessage
	if err := json.Unmarshal(src, &s); err != nil {
		return nil, fmt.Errorf("tracker: %w", err)
	}
	for k, v := range s {
		var str string
		if json.Unmarshal(v, &str) == nil {
			t.Values[k] = str
		}
	}
	if typ, ok := t.Values["type"]; ok {
		t.Type = typ
	}
	statuses, err := orderedStrings(s["statuses"])
	if err != nil {
		return nil, fmt.Errorf("tracker.statuses: %w", err)
	}
	t.Statuses = statuses
	return t, nil
}

// orderedStrings decodes a JSON object of strings and keeps its key order,
// which a Go map would lose.
func orderedStrings(raw json.RawMessage) ([][2]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	fields, err := jsonobj.Decode(raw)
	if err != nil {
		return nil, err
	}
	out := make([][2]string, 0, len(fields))
	for _, f := range fields {
		var v string
		if err := json.Unmarshal(f.Value, &v); err != nil {
			return nil, err
		}
		out = append(out, [2]string{f.Key, v})
	}
	return out, nil
}

// findTicket returns the submatch indexes of the first ticket key in s.
// A key must not follow a letter or digit. Go's regexp has no lookbehind, so
// that is checked by hand: a match glued to a letter or digit is skipped and
// the search goes on one byte later.
func (c *Config) findTicket(s string) []int {
	for off := 0; off < len(s); {
		m := c.ticketRE.FindStringSubmatchIndex(s[off:])
		if m == nil {
			return nil
		}
		start := off + m[0]
		if start == 0 || !isAlnum(s[start-1]) {
			for i := range m {
				if m[i] >= 0 {
					m[i] += off
				}
			}
			return m
		}
		off = start + 1
	}
	return nil
}

func isAlnum(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9'
}

// TicketOf returns the ticket key in s, upper-cased, or "".
func (c *Config) TicketOf(s string) string {
	m := c.findTicket(s)
	if m == nil {
		return ""
	}
	project := strings.ToUpper(s[m[2]:m[3]])
	if notTickets[project] {
		return ""
	}
	return project + "-" + s[m[4]:m[5]]
}

// StripTicket removes the first ticket key from s.
func (c *Config) StripTicket(s string) string {
	m := c.findTicket(s)
	if m == nil {
		return s
	}
	return s[:m[0]] + s[m[1]:]
}

// Section returns the string values of a config object, such as `git` or
// `tracker`, or an empty map.
func (c *Config) Section(name string) map[string]string {
	out := map[string]string{}
	var obj map[string]any
	if json.Unmarshal(c.Raw[name], &obj) == nil {
		for k, v := range obj {
			if s, ok := v.(string); ok {
				out[k] = s
			}
		}
	}
	return out
}
