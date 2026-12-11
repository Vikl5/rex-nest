package trackers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Vikl5/rex-nest/internal/adapter"
	"github.com/Vikl5/rex-nest/internal/config"
)

type jira struct {
	base, email, token string
	client             *http.Client
	page, maxPages     int
}

// Jira reads tickets from Jira Cloud's REST API.
var Jira = Adapter{
	Meta: adapter.Meta{
		Type:  "jira",
		Label: "Jira Cloud",
		About: "Ticket status, blocking links and epics come from Jira Cloud's REST API.",
		Fields: []adapter.Field{
			{Key: "url", Label: "Site URL", Placeholder: "https://example.atlassian.net", Help: "Your Jira Cloud site."},
			{Key: "JIRA_EMAIL", Env: true, Label: "Email", Placeholder: "you@example.com", Help: "The email you sign in to Jira with."},
			{Key: "JIRA_API_TOKEN", Env: true, Secret: true, Label: "API token", Placeholder: "paste a token",
				Help: "Create one at https://id.atlassian.com/manage-profile/security/api-tokens"},
		},
	},
	New: newJira,
}

func newJira(s *config.Tracker, env adapter.Env) Tracker {
	base := s.Values["url"]
	if base == "" {
		base = env("JIRA_BASE_URL")
	}
	// Jira returns at most 100 issues per page.
	page, maxPages := adapter.Paging(env, 100, 20)
	return &jira{
		base:     strings.TrimRight(base, "/"),
		email:    env("JIRA_EMAIL"),
		token:    env("JIRA_API_TOKEN"),
		client:   &http.Client{Timeout: 10 * time.Second},
		page:     page,
		maxPages: maxPages,
	}
}

func (j *jira) Name() string { return "Jira" }

func (j *jira) Setup() string {
	switch {
	case j.base == "":
		return "add your Jira site in the board's Setup view (4)"
	case j.email == "" || j.token == "":
		return "add your Jira email and API token in the board's Setup view (4)"
	}
	return ""
}

// statusError is a reply other than 2xx.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("Jira %d", int(e)) }

// api calls the REST API: a POST with body, or a GET when body is nil.
func (j *jira) api(ctx context.Context, path string, body any, out any) error {
	method := "GET"
	var rd io.Reader
	if body != nil {
		method = "POST"
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, j.base+"/rest/api/3/"+path, rd)
	if err != nil {
		return err
	}
	r.SetBasicAuth(j.email, j.token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	res, err := j.client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return statusError(res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (j *jira) Check(ctx context.Context) adapter.Check {
	if j.base == "" || j.email == "" || j.token == "" {
		return adapter.Check{Status: adapter.Bad, Text: "fill in the fields"}
	}
	var me struct {
		DisplayName string `json:"displayName"`
	}
	if err := j.api(ctx, "myself", nil, &me); err != nil {
		var code statusError
		switch {
		case errors.As(err, &code) && (code == 401 || code == 403):
			return adapter.Check{Status: adapter.Bad, Text: "wrong email or token"}
		case errors.As(err, &code) && code == 404:
			return adapter.Check{Status: adapter.Bad, Text: "no Jira site there"}
		}
		return adapter.Check{Status: adapter.Bad, Text: "can't reach it (" + reason(err) + ")"}
	}
	var projects struct {
		Values []struct {
			Key string `json:"key"`
		} `json:"values"`
	}
	keys := []string{}
	if j.api(ctx, "project/search?maxResults=50&orderBy=-lastIssueUpdatedTime", nil, &projects) == nil {
		for _, p := range projects.Values {
			keys = append(keys, p.Key)
		}
	}
	return adapter.Check{Status: adapter.OK, Text: "signed in as " + me.DisplayName, Projects: keys}
}

// reason is a short cause for a failed request, such as "no such host".
func reason(err error) string {
	var dns *net.DNSError
	var ue *url.Error
	switch {
	case errors.As(err, &dns):
		return "no such host"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded):
		return "timed out"
	case errors.As(err, &ue):
		return ue.Err.Error()
	}
	return err.Error()
}

func (j *jira) URL(key string) *string {
	if j.base == "" {
		return nil
	}
	u := j.base + "/browse/" + key
	return &u
}

type jiraStatus struct {
	Name           *string `json:"name"`
	StatusCategory *struct {
		Key string `json:"key"`
	} `json:"statusCategory"`
}

type jiraIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary    string      `json:"summary"`
		Status     *jiraStatus `json:"status"`
		IssueLinks []struct {
			Type *struct {
				Name string `json:"name"`
			} `json:"type"`
			InwardIssue *struct {
				Key    string `json:"key"`
				Fields *struct {
					Status *jiraStatus `json:"status"`
				} `json:"fields"`
			} `json:"inwardIssue"`
		} `json:"issuelinks"`
		Parent *struct {
			Key string `json:"key"`
		} `json:"parent"`
		IssueType *struct {
			Name string `json:"name"`
		} `json:"issuetype"`
	} `json:"fields"`
}

var categories = map[string]string{"new": "todo", "indeterminate": "doing", "done": "done"}

func categoryOf(s *jiraStatus) string {
	if s != nil && s.StatusCategory != nil {
		if c, ok := categories[s.StatusCategory.Key]; ok {
			return c
		}
	}
	return "todo"
}

func nameOf(s *jiraStatus) *string {
	if s == nil {
		return nil
	}
	return s.Name
}

var blockRE = regexp.MustCompile(`(?i)block`)

type blocker struct {
	key    string
	status *jiraStatus
}

// blockers lists the issues that block i.
func blockers(i jiraIssue) []blocker {
	var out []blocker
	for _, l := range i.Fields.IssueLinks {
		if l.InwardIssue == nil || l.Type == nil || !blockRE.MatchString(l.Type.Name) {
			continue
		}
		b := blocker{key: l.InwardIssue.Key}
		if l.InwardIssue.Fields != nil {
			b.status = l.InwardIssue.Fields.Status
		}
		out = append(out, b)
	}
	return out
}

// search returns every issue the JQL matches. Jira returns at most 100 per
// page and a nextPageToken while more remain.
func (j *jira) search(ctx context.Context, jql string, fields []string) ([]jiraIssue, error) {
	var issues []jiraIssue
	token := ""
	for range j.maxPages {
		req := map[string]any{"jql": jql, "fields": fields, "maxResults": j.page}
		if token != "" {
			req["nextPageToken"] = token
		}
		var page struct {
			Issues        []jiraIssue `json:"issues"`
			NextPageToken string      `json:"nextPageToken"`
			IsLast        bool        `json:"isLast"`
		}
		if err := j.api(ctx, "search/jql", req, &page); err != nil {
			return nil, err
		}
		issues = append(issues, page.Issues...)
		token = page.NextPageToken
		if page.IsLast || token == "" {
			break
		}
	}
	return issues, nil
}

func (j *jira) Issues(ctx context.Context, keys []string) (map[string]Issue, error) {
	out := map[string]Issue{}
	if len(keys) == 0 {
		return out, nil
	}
	found, err := j.search(ctx, "key in ("+strings.Join(keys, ",")+")", []string{"summary", "status", "issuelinks", "parent", "issuetype"})
	if err != nil {
		return nil, err
	}
	for _, i := range found {
		issue := Issue{
			Title:     i.Fields.Summary,
			Status:    nameOf(i.Fields.Status),
			Category:  categoryOf(i.Fields.Status),
			IsEpic:    i.Fields.IssueType != nil && strings.Contains(strings.ToLower(i.Fields.IssueType.Name), "epic"),
			BlockedBy: []Blocker{},
		}
		if i.Fields.Parent != nil {
			issue.Parent = i.Fields.Parent.Key
		}
		for _, b := range blockers(i) {
			if categoryOf(b.status) != "done" {
				issue.BlockedBy = append(issue.BlockedBy, Blocker{Key: b.key, Status: nameOf(b.status)})
			}
		}
		out[i.Key] = issue
	}
	return out, nil
}

func (j *jira) Epics(ctx context.Context, keys []string) ([]Epic, error) {
	if len(keys) == 0 {
		return []Epic{}, nil
	}
	// The epics and each epic's children, all at once.
	var epics []jiraIssue
	perEpic := make([][]jiraIssue, len(keys))
	errs := make([]error, len(keys)+1)
	var wg sync.WaitGroup
	wg.Go(func() {
		epics, errs[0] = j.search(ctx, "key in ("+strings.Join(keys, ",")+")", []string{"summary", "status"})
	})
	for n, k := range keys {
		wg.Go(func() {
			perEpic[n], errs[n+1] = j.search(ctx, "parent = "+k+" ORDER BY key ASC", []string{"summary", "status", "issuelinks", "parent"})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	out := []Epic{}
	for _, e := range epics {
		epic := Epic{Key: e.Key, Title: e.Fields.Summary, Status: nameOf(e.Fields.Status), Children: []Child{}}
		inEpic := map[string]bool{}
		var kids []jiraIssue
		for _, list := range perEpic {
			for _, c := range list {
				if c.Fields.Parent != nil && c.Fields.Parent.Key == e.Key {
					kids = append(kids, c)
					inEpic[c.Key] = true
				}
			}
		}
		for _, c := range kids {
			child := Child{Key: c.Key, Title: c.Fields.Summary, Status: nameOf(c.Fields.Status), Category: categoryOf(c.Fields.Status), BlockedBy: []string{}}
			for _, b := range blockers(c) {
				if inEpic[b.key] {
					child.BlockedBy = append(child.BlockedBy, b.key)
				}
			}
			epic.Children = append(epic.Children, child)
		}
		out = append(out, epic)
	}
	return out, nil
}
