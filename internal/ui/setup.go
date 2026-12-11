package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vikl5/rex-nest/internal/adapter"
	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/hosts"
	"github.com/Vikl5/rex-nest/internal/model"
	"github.com/Vikl5/rex-nest/internal/settings"
	"github.com/Vikl5/rex-nest/internal/trackers"
	"github.com/Vikl5/rex-nest/internal/util"
)

// The Setup view: the git host, the issue tracker and the other settings, as a
// form that writes config.json and the env file. Without a config it opens as
// a welcome screen that shows what it found.

// viewChoices are the views the board can open on: all but Setup.
var viewChoices = func() (out [][2]string) {
	for _, v := range views {
		if v.key != viewSetup {
			out = append(out, [2]string{string(v.key), v.label})
		}
	}
	return out
}()

var keyRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// demoConfig is what the form shows in demo mode, never your settings, so
// screenshots stay fictional.
const demoConfig = `{"git":{"type":"github"},"tracker":{"type":"jira","url":"https://example.atlassian.net"},"projects":["SHOP"],"worktrees":"~/worktrees"}`

// form holds the Setup view's values by row id: "git" and "tracker" (adapter
// types, or "none"), "projects", "worktrees", "view", "refresh", and adapter
// fields as "scope:type:key".
type form struct {
	values  map[string]string
	touched map[string]bool
}

type setupRow struct {
	id, label   string
	kind        string // choice, text or button
	indent, gap bool
	secret      bool
	placeholder string
	suffix      string
	field       *adapter.Field
	options     [][2]string
}

// scopes are the form's two adapter choices.
var scopes = []string{"git", "tracker"}

// metasOf lists the adapters of a scope, "git" or "tracker".
func metasOf(scope string) []adapter.Meta {
	if scope == "git" {
		return adapter.Metas(hosts.Adapters)
	}
	return adapter.Metas(trackers.Adapters)
}

// metaOf returns the adapter of a type in a scope, or nil when there is none.
func metaOf(scope, typ string) *adapter.Meta {
	list := metasOf(scope)
	if i := slices.IndexFunc(list, func(m adapter.Meta) bool { return m.Type == typ }); i >= 0 {
		return &list[i]
	}
	return nil
}

func fieldsOf(scope, typ string) []adapter.Field {
	if m := metaOf(scope, typ); m != nil {
		return m.Fields
	}
	return nil
}

// section decodes a config object such as `tracker`. ok is false when the
// key is missing; null reads as an empty, present object.
func section(raw map[string]json.RawMessage, key string) (obj map[string]any, null, ok bool) {
	v, ok := raw[key]
	if !ok {
		return nil, false, false
	}
	if string(v) == "null" {
		return nil, true, true
	}
	if json.Unmarshal(v, &obj) != nil || obj == nil {
		obj = map[string]any{}
	}
	return obj, false, true
}

// valueText shows a config value as text: strings as they are, numbers as
// written, anything else as JSON.
func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// initialForm starts from the config in effect, so opening setup again shows
// what you have.
func initialForm(cfg *config.Config, demo bool) *form {
	raw := cfg.Raw
	env := cfg.Getenv
	if demo {
		raw = map[string]json.RawMessage{}
		json.Unmarshal([]byte(demoConfig), &raw)
		env = func(k string) string {
			if k == "JIRA_EMAIL" {
				return "ada@example.com"
			}
			return ""
		}
	}
	current := map[string]map[string]any{}
	if t, null, ok := section(raw, "tracker"); ok && !null {
		current["tracker"] = t
	} else if j, null, ok := section(raw, "jira"); ok && !null {
		j["type"] = "jira"
		current["tracker"] = j
	}
	if g, null, ok := section(raw, "git"); !ok {
		current["git"] = map[string]any{"type": "github"}
	} else if !null && g["type"] != "none" {
		if _, has := g["type"]; !has {
			g["type"] = "github"
		}
		current["git"] = g
	}

	f := &form{values: map[string]string{"git": "none", "tracker": "none", "view": string(viewAgents), "refresh": "30"}, touched: map[string]bool{}}
	if t, ok := current["git"]["type"].(string); ok {
		f.values["git"] = t
	}
	if t, ok := current["tracker"]["type"].(string); ok {
		f.values["tracker"] = t
	}
	var projects any
	json.Unmarshal(raw["projects"], &projects)
	f.values["projects"] = strings.Join(config.ParseList(projects), ", ")
	var wt any
	json.Unmarshal(raw["worktrees"], &wt)
	f.values["worktrees"] = valueText(wt)
	var view string
	if json.Unmarshal(raw["view"], &view) == nil && slices.ContainsFunc(viewChoices, func(c [2]string) bool { return c[0] == view }) {
		f.values["view"] = view
	}
	var refresh any
	if json.Unmarshal(raw["refresh"], &refresh) == nil && refresh != nil {
		f.values["refresh"] = valueText(refresh)
	}
	for _, scope := range scopes {
		for _, m := range metasOf(scope) {
			for _, fd := range m.Fields {
				id := scope + ":" + m.Type + ":" + fd.Key
				switch {
				case fd.Env:
					f.values[id] = env(fd.Key)
				case valueText(current[scope]["type"]) == m.Type:
					f.values[id] = valueText(current[scope][fd.Key])
				}
			}
		}
	}
	return f
}

// settingsOf returns the chosen adapter's settings for a scope, "git" or
// "tracker": its config.json values with the type first, or with env set,
// the values kept in the env file.
func (f *form) settingsOf(scope string, env bool) [][2]string {
	typ := f.get(scope)
	var out [][2]string
	if !env {
		out = append(out, [2]string{"type", typ})
	}
	for _, fd := range fieldsOf(scope, typ) {
		if fd.Env == env {
			out = append(out, [2]string{fd.Key, strings.TrimSpace(f.values[scope+":"+typ+":"+fd.Key])})
		}
	}
	return out
}

func (f *form) get(id string) string { return f.values[id] }

// set changes a value as the user did, so saving writes it.
func (f *form) set(id, v string) {
	f.values[id] = v
	f.touched[id] = true
}

func (f *form) rows() []setupRow {
	var rows []setupRow
	// An adapter choice, then the chosen adapter's fields.
	adapterRows := func(scope, label string, gap bool) {
		var options [][2]string
		for _, m := range metasOf(scope) {
			options = append(options, [2]string{m.Type, m.Label})
		}
		rows = append(rows, setupRow{id: scope, label: label, kind: "choice", gap: gap, options: append(options, [2]string{"none", "None"})})
		typ := f.get(scope)
		for _, fd := range fieldsOf(scope, typ) {
			rows = append(rows, setupRow{id: scope + ":" + typ + ":" + fd.Key, label: fd.Label, kind: "text", indent: true,
				secret: fd.Secret, placeholder: fd.Placeholder, field: &fd})
		}
	}
	adapterRows("git", "Git host", false)
	adapterRows("tracker", "Issue tracker", true)
	rows = append(rows,
		setupRow{id: "projects", label: "Ticket prefixes", kind: "text", gap: true, placeholder: "any KEY-123"},
		setupRow{id: "worktrees", label: "Worktrees folder", kind: "text", placeholder: "none"},
		setupRow{id: "view", label: "First view", kind: "choice", gap: true, options: viewChoices},
		setupRow{id: "refresh", label: "Refresh every", kind: "text", suffix: " seconds", placeholder: "30"},
		setupRow{id: "save", kind: "button", gap: true},
	)
	return rows
}

// wrapWords cuts text into lines of at most w columns, at spaces.
func wrapWords(text string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && width(line)+1+width(word) > w {
			out = append(out, line)
			line = word
		} else if line != "" {
			line += " " + word
		} else {
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func isWorktree(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.Mode().IsRegular()
}

// scanRoot returns one worktree path per <repo> folder under root that holds
// <branch> worktrees.
func scanRoot(root string) []string {
	repos, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range repos {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		branches, _ := os.ReadDir(filepath.Join(root, d.Name()))
		for _, b := range branches {
			if p := filepath.Join(root, d.Name(), b.Name()); b.IsDir() && isWorktree(p) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// countHosts counts which git hosts the repos in dirs live on.
func countHosts(ctx context.Context, dirs []string) model.Counts {
	var c model.Counts
	for _, dir := range dirs {
		remote, _ := util.Run(ctx, 3*time.Second, "git", "-C", dir, "remote", "get-url", "origin")
		if h := hosts.Of(strings.TrimSpace(remote)); h != "other" {
			c.Add(h)
		}
	}
	return c
}

var commonRoots = []string{"~/worktrees", "~/code/worktrees", "~/Code/worktrees", "~/src/worktrees", "~/dev/worktrees", "~/projects/worktrees"}

type foundWorktrees struct {
	root  string
	repos int
}

// findRepos finds the worktrees folder (where your agents work, if that's a
// worktree, or a common spot) and the git hosts of your repos, from the
// worktrees or else from the folders agents work in.
func findRepos(ctx context.Context, d *model.Data, demo bool) (*foundWorktrees, model.Counts) {
	if demo {
		return &foundWorktrees{"~/worktrees", 4}, model.Counts{{Key: "github", N: 4}}
	}
	agents := allAgents(d)
	var votes model.Counts
	for _, a := range agents {
		if a.Cwd != "" && isWorktree(a.Cwd) {
			votes.Add(filepath.Dir(filepath.Dir(a.Cwd)))
		}
	}
	roots := votes.Sorted()
	for _, r := range commonRoots {
		roots = append(roots, config.Expand(r))
	}
	for _, root := range roots {
		if found := scanRoot(root); len(found) > 0 {
			return &foundWorktrees{config.Tilde(root), len(found)}, countHosts(ctx, found)
		}
	}
	var cwds []string
	for _, a := range agents {
		if a.Cwd != "" && !slices.Contains(cwds, a.Cwd) {
			cwds = append(cwds, a.Cwd)
		}
	}
	return nil, countHosts(ctx, cwds)
}

// findKeys returns the ticket-key prefixes seen in your branches, PR titles,
// agent names and worktree folders, most used first.
func findKeys(cfg *config.Config, d *model.Data, wt *foundWorktrees, demo bool) []string {
	count := slices.Clone(d.Prefixes)
	if len(count) == 0 {
		for _, t := range d.Tickets {
			p, _, _ := strings.Cut(t.Key, "-")
			count.Add(p)
		}
	}
	if wt != nil && !demo {
		root := config.Expand(wt.root)
		repos, _ := os.ReadDir(root)
		for _, repo := range repos {
			if !repo.IsDir() {
				continue
			}
			branches, _ := os.ReadDir(filepath.Join(root, repo.Name()))
			for _, b := range branches {
				if key := cfg.TicketOf(b.Name()); key != "" {
					p, _, _ := strings.Cut(key, "-")
					count.Add(p)
				}
			}
		}
	}
	keys := count.Sorted()
	return keys[:min(6, len(keys))]
}

type setupView struct {
	b       *board
	form    *form
	row     int
	edit    bool
	draft   string
	checks  map[string]*adapter.Check
	seq     map[string]int
	checked bool
	welcome bool
	scroll  int

	// What detect found; the looked flags tell "not looked yet" from "found nothing".
	wtLooked, hostsLooked, keysLooked bool
	worktrees                         *foundWorktrees
	hosts                             model.Counts
	keys                              []string
}

func newSetupView(b *board) *setupView {
	cfg := b.cfg
	st := &setupView{b: b, form: initialForm(cfg, b.demo), checks: map[string]*adapter.Check{}, seq: map[string]int{},
		welcome: !cfg.HasConfig && !b.demo || b.demo && cfg.Setup}
	if b.demo && st.welcome {
		st.form.values["tracker"] = "none"
	}
	return st
}

func (st *setupView) editing() bool { return st.edit }

func (st *setupView) current() setupRow {
	rows := st.form.rows()
	return rows[min(st.row, len(rows)-1)]
}

func (st *setupView) rowIndex(id string) int {
	return slices.IndexFunc(st.form.rows(), func(r setupRow) bool { return r.id == id })
}

// runCheck runs fn in the background and stores its result under name, unless
// a newer check of the same name started meanwhile. then runs after that, on
// the board's loop.
func (st *setupView) runCheck(name string, fn func(context.Context) adapter.Check, then func()) {
	st.seq[name]++
	seq := st.seq[name]
	st.checks[name] = &adapter.Check{Status: adapter.Pending, Text: "checking…"}
	go func() {
		result := fn(st.b.ctx)
		st.b.post(func() {
			if st.seq[name] == seq {
				st.checks[name] = &result
			}
			if then != nil {
				then()
			}
		})
	}()
}

func (st *setupView) checkWorktrees() {
	raw := strings.TrimSpace(st.form.get("worktrees"))
	switch {
	case st.b.demo:
		st.checks["worktrees"] = &adapter.Check{Text: pick(raw != "", "not checked in demo mode", "off")}
	case raw == "":
		if _, err := os.ReadDir(config.Expand("~/worktrees")); err == nil {
			st.checks["worktrees"] = &adapter.Check{Text: "found ~/worktrees"}
		} else {
			st.checks["worktrees"] = &adapter.Check{Text: "off"}
		}
	default:
		entries, err := os.ReadDir(config.Expand(raw))
		if err != nil {
			st.checks["worktrees"] = &adapter.Check{Status: adapter.Bad, Text: "folder not found"}
			return
		}
		n := 0
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				n++
			}
		}
		st.checks["worktrees"] = &adapter.Check{Status: adapter.OK, Text: util.Plural(n, "repo folder")}
	}
}

func (st *setupView) checkLocal() {
	st.checkWorktrees()
	var bad []string
	for _, p := range config.ParseList(st.form.get("projects")) {
		if !keyRE.MatchString(p) {
			bad = append(bad, p)
		}
	}
	var known []string
	if c := st.checks["tracker"]; c != nil {
		known = c.Projects
	}
	switch {
	case len(bad) > 0:
		st.checks["projects"] = &adapter.Check{Status: adapter.Bad, Text: "not a prefix: " + strings.Join(bad, ", ")}
	case len(known) > 0:
		label := "Tracker"
		if m := metaOf("tracker", st.form.get("tracker")); m != nil {
			label = m.Label
		}
		st.checks["projects"] = &adapter.Check{Text: label + " projects: " + strings.Join(known, ", ")}
	default:
		st.checks["projects"] = &adapter.Check{}
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(st.form.get("refresh")), 64)
	if err == nil && n == float64(int(n)) && n >= 5 {
		st.checks["refresh"] = &adapter.Check{}
	} else {
		st.checks["refresh"] = &adapter.Check{Status: adapter.Bad, Text: "5 or more"}
	}
}

// check checks the local fields and, in the background, the given adapters.
func (st *setupView) check(scopes ...string) {
	st.checkLocal()
	for _, scope := range scopes {
		typ := st.form.get(scope)
		if metaOf(scope, typ) == nil {
			var elsewhere []string
			if scope == "git" {
				for _, h := range st.hosts {
					if hosts.Find(h.Key) == nil {
						elsewhere = append(elsewhere, hosts.NameOf(h.Key))
					}
				}
			}
			text := "off"
			if len(elsewhere) > 0 {
				text = "off · " + strings.Join(elsewhere, " and ") + " isn't supported yet"
			}
			st.checks[scope] = &adapter.Check{Text: text}
			continue
		}
		if st.b.demo {
			if scope == "git" {
				st.checks[scope] = &adapter.Check{Status: adapter.OK, Text: "signed in as ada"}
			} else {
				st.checks[scope] = &adapter.Check{Status: adapter.OK, Text: "signed in as Ada Lovelace", Projects: []string{"SHOP", "OPS"}}
			}
			continue
		}
		vals := map[string]string{}
		for _, kv := range st.form.settingsOf(scope, false) {
			vals[kv[0]] = kv[1]
		}
		envVals := map[string]string{}
		for _, kv := range st.form.settingsOf(scope, true) {
			envVals[kv[0]] = kv[1]
		}
		env := func(k string) string {
			if v, ok := envVals[k]; ok {
				return v
			}
			return st.b.cfg.Getenv(k)
		}
		if scope == "git" {
			h := hosts.Find(typ).New(vals, env, st.b.cfg.TicketOf)
			st.runCheck(scope, h.Check, nil)
		} else {
			t := trackers.Find(typ).New(&config.Tracker{Type: typ, Values: vals}, env)
			// The tracker's projects feed the prefixes check.
			st.runCheck(scope, t.Check, st.checkLocal)
		}
	}
}

func (st *setupView) detect() {
	f := st.form
	st.worktrees, st.hosts = findRepos(st.b.ctx, st.b.data, st.b.demo)
	st.wtLooked, st.hostsLooked = true, true
	if st.worktrees != nil {
		f.values["worktrees"] = st.worktrees.root
	}
	// Pull requests come from a host with an adapter that some of your repos
	// are on. With no repos to go by, GitHub stays the default; with repos
	// only elsewhere, PRs are off.
	var supported []string
	for _, h := range st.hosts.Sorted() {
		if hosts.Find(h) != nil {
			supported = append(supported, h)
		}
	}
	if !f.touched["git"] {
		switch {
		case len(supported) > 0:
			f.values["git"] = supported[0]
		case len(st.hosts) > 0:
			f.values["git"] = "none"
		default:
			f.values["git"] = "github"
		}
	}
	if st.b.data != nil {
		st.keys = findKeys(st.b.cfg, st.b.data, st.worktrees, st.b.demo)
		st.keysLooked = true
		f.values["projects"] = strings.Join(st.keys, ", ")
	}
	env := st.b.cfg.Getenv
	if st.b.demo {
		env = func(string) string { return "" }
	}
	if f.get("tracker") == "none" && env("JIRA_EMAIL") != "" && env("JIRA_API_TOKEN") != "" && env("JIRA_BASE_URL") != "" {
		f.values["tracker"] = "jira"
		f.values["tracker:jira:url"] = env("JIRA_BASE_URL")
	}
}

func (st *setupView) open() {
	if st.checked {
		return
	}
	st.checked = true
	if st.welcome {
		st.detect()
	}
	st.check(scopes...)
}

// onData runs when new board data arrives: the welcome screen can now read
// your branches and agents.
func (st *setupView) onData() {
	if !st.welcome || !st.checked {
		return
	}
	if !st.keysLooked || st.worktrees == nil {
		git := st.form.get("git")
		st.detect()
		st.checkLocal()
		if st.form.get("git") != git {
			st.check("git")
		}
	}
}

func (st *setupView) leaveWelcome() {
	st.welcome = false
	st.row = 0
}

func (st *setupView) addJira() {
	f := st.form
	st.welcome = false
	if f.get("tracker") != "jira" {
		f.set("tracker", "jira")
	}
	rows := f.rows()
	empty := slices.IndexFunc(rows, func(r setupRow) bool { return strings.HasPrefix(r.id, "tracker:jira:") && f.get(r.id) == "" })
	st.row = pick(empty >= 0, empty, st.rowIndex("tracker"))
	st.check("tracker")
	if empty >= 0 {
		st.startEdit()
	}
}

func (st *setupView) save() {
	st.checkLocal()
	for _, k := range []string{"projects", "refresh"} {
		if c := st.checks[k]; c != nil && c.Status == adapter.Bad {
			st.row = st.rowIndex(k)
			st.b.say("Fix "+strings.ToLower(st.form.rows()[st.row].label)+" first", sYellow)
			return
		}
	}
	if st.b.demo {
		st.b.say("Demo mode: settings aren't saved", sBlue)
		return
	}
	cfg := st.b.cfg
	file := config.ReadJSON(cfg.File)
	f := st.form
	var c settings.Change
	set := func(k string, v any) { c.Set = append(c.Set, settings.Setting{Key: k, Value: v}) }

	if f.get("git") == "none" {
		set("git", map[string]string{"type": "none"})
	} else {
		var base json.RawMessage
		if g, _, _ := section(file, "git"); g != nil && g["type"] == f.get("git") {
			base = file["git"]
		}
		set("git", settings.Merge(base, f.settingsOf("git", false)))
	}
	if f.get("tracker") == "none" {
		c.Unset = append(c.Unset, "tracker", "jira")
	} else {
		var base json.RawMessage
		if t, _, _ := section(file, "tracker"); t != nil && t["type"] == f.get("tracker") {
			base = file["tracker"]
		} else if j, null, ok := section(file, "jira"); f.get("tracker") == "jira" && ok && !null && j != nil {
			base = file["jira"]
		}
		set("tracker", settings.Merge(base, f.settingsOf("tracker", false)))
		c.Unset = append(c.Unset, "jira")
	}
	for _, scope := range scopes {
		typ := f.get(scope)
		for _, fd := range fieldsOf(scope, typ) {
			if id := scope + ":" + typ + ":" + fd.Key; fd.Env && f.touched[id] {
				c.Env = append(c.Env, [2]string{fd.Key, strings.TrimSpace(f.values[id])})
			}
		}
	}
	if projects := config.ParseList(f.get("projects")); len(projects) > 0 {
		set("projects", projects)
	} else {
		c.Unset = append(c.Unset, "projects")
	}
	if wt := strings.TrimSpace(f.get("worktrees")); wt != "" {
		set("worktrees", wt)
	} else {
		c.Unset = append(c.Unset, "worktrees")
	}
	set("view", f.get("view"))
	refresh, _ := strconv.ParseFloat(strings.TrimSpace(f.get("refresh")), 64)
	set("refresh", refresh)
	if err := settings.Save(settings.PathsIn(cfg.Dir), c); err != nil {
		st.b.say("! Couldn't save: "+err.Error(), sRed)
		return
	}
	st.b.say("Saved. Restarting…", sGreen)
	time.AfterFunc(300*time.Millisecond, func() { st.b.post(st.b.restart) })
}

func (st *setupView) startEdit() {
	st.edit = true
	st.draft = st.form.get(st.current().id)
}

func (st *setupView) commit() {
	r := st.current()
	st.form.set(r.id, strings.TrimSpace(st.draft))
	st.edit = false
	st.row = min(st.row+1, len(st.form.rows())-1)
	switch {
	case strings.HasPrefix(r.id, "git"):
		st.check("git")
	case strings.HasPrefix(r.id, "tracker"):
		st.check("tracker")
	default:
		st.check()
	}
}

func (st *setupView) cycle(dir int) {
	r := st.current()
	if r.kind != "choice" {
		return
	}
	v := st.form.get(r.id)
	i := slices.IndexFunc(r.options, func(o [2]string) bool { return o[0] == v })
	n := len(r.options)
	st.form.set(r.id, r.options[(i+dir+n)%n][0])
	if r.id == "git" || r.id == "tracker" {
		st.check(r.id)
	}
}

func (st *setupView) move(d int) {
	st.row = max(0, min(len(st.form.rows())-1, st.row+d))
}

func (st *setupView) activate() {
	switch r := st.current(); r.kind {
	case "button":
		st.save()
	case "choice":
		st.cycle(1)
	default:
		st.startEdit()
	}
}

var lastWordRE = regexp.MustCompile(`\S*\s*$`)

// key handles a key and reports whether it used it, so the board doesn't act
// on it too.
func (st *setupView) key(k string) bool {
	if st.welcome {
		switch k {
		case "\r", "\n":
			st.save()
		case "j":
			st.addJira()
		case "e":
			st.leaveWelcome()
		case "r":
			st.detect()
			st.check(scopes...)
		default:
			return false
		}
		return true
	}
	if st.edit {
		switch {
		case k == "\r" || k == "\n" || k == "\t":
			st.commit()
		case k == "\x1b":
			st.edit = false
		case k == "\x7f" || k == "\b":
			if r := []rune(st.draft); len(r) > 0 {
				st.draft = string(r[:len(r)-1])
			}
		case k == "\x15":
			st.draft = ""
		case k == "\x17":
			st.draft = lastWordRE.ReplaceAllString(st.draft, "")
		case !strings.HasPrefix(k, "\x1b") && k >= " ":
			st.draft += k
		}
		return true
	}
	switch k {
	case "\x1b[A", "k", "\x1b[Z":
		st.move(-1)
	case "\x1b[B", "j", "\t":
		st.move(1)
	case "\x1b[D", "h":
		st.cycle(-1)
	case "\x1b[C", "l":
		st.cycle(1)
	case "\r", "\n":
		st.activate()
	case "s":
		st.save()
	case "r":
		st.check(scopes...)
	default:
		return false
	}
	return true
}

func (st *setupView) click(id string, again bool) {
	switch id {
	case "@save":
		st.save()
		return
	case "@jira":
		st.addJira()
		return
	case "@edit":
		st.leaveWelcome()
		return
	}
	if st.welcome {
		return
	}
	i := st.rowIndex(id)
	if i < 0 {
		return
	}
	if st.edit && i != st.row {
		st.commit()
	}
	st.row = i
	if again {
		st.activate()
	}
}

// checkLook is how a check's status shows: an icon in its colour.
var checkLook = map[adapter.Status]Seg{adapter.Info: {"○", sMuted}, adapter.Pending: {"◐", sBlue}, adapter.OK: {"✓", sGreen}, adapter.Bad: {"✗", sYellow}}

func statusSegs(c *adapter.Check) []Seg {
	switch {
	case c == nil || c.Text == "":
		return nil
	case c.Status == adapter.Info:
		return []Seg{{c.Text, sMuted}}
	}
	look := checkLook[c.Status]
	return []Seg{{look.Text + " ", look.Style}, {c.Text, look.Style}}
}

// found is one line of the welcome screen: a label, and an icon and text in
// the look of a check status.
type found struct {
	label string
	icon  Seg
	text  string
	style Style
}

// foundAs is a welcome line that looks like status s; good news is plain text.
func foundAs(label string, s adapter.Status, text string) found {
	look := checkLook[s]
	return found{label, look, text, pick(s == adapter.OK, sText, look.Style)}
}

// fromCheck is a welcome line for an adapter check: okText when it passed,
// and "checking…" while it runs or before it starts.
func fromCheck(label string, c *adapter.Check, okText string) found {
	switch {
	case c == nil || c.Status == adapter.Pending:
		return foundAs(label, adapter.Pending, "checking…")
	case c.Status == adapter.OK:
		return foundAs(label, adapter.OK, okText)
	}
	return foundAs(label, c.Status, c.Text)
}

// hostRows has one row per git host your repos are on, or the chosen host
// when there are no repos to go by. A git check that didn't pass shows as a
// problem.
func (st *setupView) hostRows() []found {
	git, c := st.form.get("git"), st.checks["git"]
	failed := c != nil && c.Status != adapter.Pending && c.Status != adapter.OK
	switch {
	case !st.hostsLooked:
		return []found{foundAs("Git host", adapter.Pending, "looking…")}
	case len(st.hosts) == 0 && git == "none":
		return []found{foundAs("Git host", adapter.Info, "none found · e to choose one")}
	case len(st.hosts) == 0 && c == nil:
		return []found{foundAs(hosts.NameOf(git), adapter.Bad, "")}
	case len(st.hosts) == 0 && failed:
		return []found{foundAs(hosts.NameOf(git), adapter.Bad, c.Text)}
	case len(st.hosts) == 0:
		return []found{fromCheck(hosts.NameOf(git), c, c.Text)}
	}
	var out []found
	list := slices.Clone(st.hosts)
	slices.SortStableFunc(list, func(a, b model.Count) int { return b.N - a.N })
	for _, h := range list[:min(3, len(list))] {
		name, repos := hosts.NameOf(h.Key), util.Plural(h.N, "repo")
		switch {
		case hosts.Find(h.Key) == nil:
			out = append(out, foundAs(name, adapter.Info, repos+" · PR status not supported yet"))
		case h.Key != git:
			out = append(out, foundAs(name, adapter.Info, repos+" · off"))
		case failed:
			out = append(out, foundAs(name, adapter.Bad, c.Text+" · "+repos))
		case c == nil:
			out = append(out, fromCheck(name, nil, ""))
		default:
			out = append(out, fromCheck(name, c, c.Text+" · "+repos))
		}
	}
	return out
}

// labelsOf names the adapters of a scope, such as "GitHub" or "Jira Cloud".
func labelsOf(scope, sep string) string {
	var labels []string
	for _, m := range metasOf(scope) {
		labels = append(labels, m.Label)
	}
	return strings.Join(labels, sep)
}

func (st *setupView) renderWelcome(W, top, H int) []string {
	var lines []string
	blank := strings.Repeat(" ", W)
	f := st.form
	tracker := trackers.Find(f.get("tracker"))
	items := st.hostRows()
	switch wt := st.worktrees; {
	case !st.wtLooked:
		items = append(items, foundAs("Worktrees", adapter.Pending, "looking…"))
	case wt != nil:
		items = append(items, foundAs("Worktrees", adapter.OK, wt.root+" · "+util.Plural(wt.repos, "repo")))
	default:
		items = append(items, foundAs("Worktrees", adapter.Info, "none found · e to pick a folder"))
	}
	switch {
	case !st.keysLooked:
		items = append(items, foundAs("Ticket keys", adapter.Pending, "looking at your branches and PRs…"))
	case len(st.keys) > 0:
		items = append(items, foundAs("Ticket keys", adapter.OK, strings.Join(st.keys, ", ")+" · from your branches, PRs and worktrees"))
	default:
		items = append(items, foundAs("Ticket keys", adapter.Info, "any KEY-123 · none seen yet"))
	}
	if tracker != nil {
		c := st.checks["tracker"]
		okText := tracker.Label
		if c != nil {
			okText += " · " + c.Text
		}
		items = append(items, fromCheck("Issue tracker", c, okText))
	} else {
		items = append(items, foundAs("Issue tracker", adapter.Info, "none · j to add "+labelsOf("tracker", " or ")))
	}
	lines = append(lines, blank, fit([]Seg{{"   ", ""}, {"Welcome to Nest. ", sBold}, {"Here's what I found:", sText}}, W), blank)
	for _, it := range items {
		lines = append(lines, fit([]Seg{{"   ", ""}, it.icon, {"  ", ""}, {it.label, sBold}}, 22)+fit([]Seg{{it.text, it.style}}, W-22))
	}
	lines = append(lines, blank)
	buttons := []struct {
		id, k, label string
		style        Style
	}{
		{"@save", "⏎", " Looks good ", bGreen},
		{"@jira", "j", pick(tracker != nil, " Change Jira ", " Add Jira "), sText},
		{"@edit", "e", " Edit ", sText},
	}
	x := 5
	segs := []Seg{{"     ", ""}}
	y := top + len(lines)
	for _, bt := range buttons {
		w := width(bt.k) + width(bt.label)
		st.b.hits = append(st.b.hits, hit{"setup:" + bt.id, x, x + w - 1, y, y})
		segs = append(segs, Seg{bt.k, bCyan}, Seg{bt.label, bt.style}, Seg{"    ", ""})
		x += w + 4
	}
	lines = append(lines, fit(segs, W))
	for len(lines) < H {
		lines = append(lines, blank)
	}
	return lines[:H]
}

func (st *setupView) render(W, top, H int) []string {
	if st.welcome {
		return st.renderWelcome(W, top, H)
	}
	blank := strings.Repeat(" ", W)
	const labelW = 20
	valueW := max(24, min(46, (W-6-labelW)/2))
	statusW := max(0, W-4-labelW-valueW-2)
	rows := st.form.rows()
	st.row = min(st.row, len(rows)-1)
	type line struct {
		id   string
		sel  bool
		text string
	}
	all := []line{{text: blank}}
	for i, r := range rows {
		if r.gap {
			all = append(all, line{text: blank})
		}
		sel := i == st.row
		v := st.form.get(r.id)
		var value []Seg
		switch {
		case r.kind == "choice":
			for _, o := range r.options {
				on := o[0] == v
				value = append(value, Seg{pick(on, "● ", "○ "), pick(on, sCyan, sMuted)},
					Seg{o[1], pick(on, pick(sel, sBold, sText), sMuted)}, Seg{"   ", ""})
			}
		case r.kind == "button":
			value = []Seg{{" Save and restart ", pick(sel, bGreen, sGreen)}, {"  s", sMuted}}
		case sel && st.edit:
			shown := st.draft
			if r.secret {
				shown = strings.Repeat("•", min(width(st.draft), valueW-2))
			}
			runes := []rune(shown)
			tail := string(runes[max(0, len(runes)-(valueW-2)):])
			value = []Seg{{tail, sText}, {"▏", bCyan}}
		case v != "":
			text := v
			switch {
			case r.secret:
				text = strings.Repeat("•", min(width(v), 20))
			case r.id == "worktrees":
				text = config.Tilde(config.Expand(v))
			}
			value = []Seg{{text, sText}, {r.suffix, sMuted}}
		default:
			value = []Seg{{r.placeholder, sMuted}}
		}
		label := []Seg{{pick(r.indent, "  ", "") + r.label, pick(sel, bCyan, pick(r.indent, sMuted, sText))}}
		var status []Seg
		if !strings.Contains(r.id, ":") {
			status = statusSegs(st.checks[r.id])
		}
		lead := fit([]Seg{{"  ", ""}, {pick(sel, "▸ ", "  "), bCyan}}, 4) + fit(label, labelW)
		text := lead + fit(value, valueW+2+statusW)
		if len(status) > 0 {
			text = lead + fit(value, valueW) + "  " + fit(status, statusW)
		}
		all = append(all, line{r.id, sel, text})
	}
	selAt := slices.IndexFunc(all, func(l line) bool { return l.sel })
	st.scroll = max(0, min(st.scroll, selAt-1, len(all)-H))
	if selAt >= st.scroll+H {
		st.scroll = selAt - H + 1
	}
	var lines []string
	for i, l := range all[st.scroll:min(len(all), st.scroll+H)] {
		if l.id != "" {
			st.b.hits = append(st.b.hits, hit{"setup:" + l.id, 0, W - 1, top + i, top + i})
		}
		lines = append(lines, l.text)
	}
	for len(lines) < H {
		lines = append(lines, blank)
	}
	return lines
}

func (st *setupView) chips() []Seg {
	switch {
	case st.welcome:
		return []Seg{{"Welcome  ", sBold}, {"Check what Nest found, then press ⏎ to start.", sMuted}}
	case len(st.form.touched) > 0:
		return []Seg{{"Setup  ", sBold}, {"Unsaved changes. Press s to save, or switch views to leave them.", sYellow}}
	}
	return []Seg{{"Setup  ", sBold}, {"Choose your git host and issue tracker, then press s to save.", sMuted}}
}

// panel is the help at the bottom: a title, lines of text and the keys.
func (st *setupView) panel(W int) (title []Seg, body [][]Seg, keys [][2]string) {
	cfg := st.b.cfg
	para := func(text string, style Style) {
		for _, l := range wrapWords(text, W-6) {
			body = append(body, []Seg{{l, style}})
		}
	}
	say := func(text string) { para(text, sText) }
	where := func(text string) { para(text, sMuted) }
	if st.welcome {
		say("Nest looked at the GitHub CLI, your Rex agents and your folders. Nothing is saved until you press ⏎.")
		where("Change any of it later in the Setup tab (4), or in " + config.Tilde(cfg.File) + ".")
		where("Supported so far: " + labelsOf("git", ", ") + " for pull requests, " + labelsOf("tracker", ", ") + " for tickets. Agents and worktrees work with any host.")
		return []Seg{{"Welcome", sBold}}, body, [][2]string{{"⏎", "looks good"}, {"j", "add Jira"}, {"e", "edit"}, {"r", "look again"}}
	}
	r := st.current()
	f := st.form
	switch {
	case r.id == "git" || r.id == "tracker":
		if m := metaOf(r.id, f.get(r.id)); m != nil {
			say(m.About)
		} else {
			say(map[string]string{
				"git":     "Without a git host the board shows agents, worktrees and tickets, but no pull requests.",
				"tracker": "Without a tracker, tickets come from the keys in branch names, PR titles and agent names.",
			}[r.id])
		}
		where("Only " + labelsOf(r.id, " and ") + " so far. Saved in config.json as " + r.id + ".")
	case r.field != nil:
		say(r.field.Help)
		if r.field.Env {
			where("Saved in " + config.Tilde(cfg.EnvFile) + ", which only you can read. A variable already set in your environment wins.")
		} else {
			where("Saved in config.json.")
		}
	case r.id == "projects":
		say("The prefixes of your ticket keys, separated by commas, such as SHOP, OPS. rex-nest looks for them in branch names, PR titles and agent names.")
		where("Leave it empty to match any upper-case key like ABC-123.")
	case r.id == "worktrees":
		say("A folder laid out as <repo>/<branch>. Each worktree is linked to its ticket by the branch name, and the board can open it in a new tab.")
		where("Leave it empty to skip worktrees.")
	case r.id == "view":
		say("The view the board opens on. You can switch any time with 1, 2 and 3.")
	case r.id == "refresh":
		say("How often the board fetches pull requests, tickets and agents. All open boards share one refresh.")
	default:
		say("Writes " + config.Tilde(cfg.File) + ", plus the env file for secrets you changed, and restarts the board with the new settings.")
		where("Other keys in config.json, such as tracker.statuses, are kept.")
	}
	if c := st.checks[r.id]; c != nil && c.Text != "" && c.Status != adapter.Pending {
		mark := map[adapter.Status]string{adapter.OK: "✓", adapter.Bad: "✗"}[c.Status]
		where(util.Or(mark, "·") + " " + c.Text)
	}
	switch {
	case st.edit:
		keys = [][2]string{{"⏎", "done"}, {"esc", "cancel"}, {"ctrl+u", "clear"}}
	default:
		keys = [][2]string{{"↑↓", "move"}}
		switch r.kind {
		case "choice":
			keys = append(keys, [2]string{"←→", "change"})
		case "button":
			keys = append(keys, [2]string{"⏎", "save"})
		default:
			keys = append(keys, [2]string{"⏎", "edit"})
		}
		keys = append(keys, [2]string{"s", "save"}, [2]string{"r", "check again"})
	}
	return []Seg{{pick(r.kind == "button", "Save", r.label), sBold}}, body, keys
}
