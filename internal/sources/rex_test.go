package sources

import "testing"

func TestParseEvent(t *testing.T) {
	status := func(block, app string) string {
		return `{"payload":{"event":{"type":"block_event","payload":{"block_id":"` + block + `","name":"program_status_changed","payload":{"record":{"app":"` + app + `"}}}}}}`
	}
	cases := []struct {
		line string
		want AgentEvent
		ok   bool
	}{
		{status("b1", "claude-code"), AgentEvent{"b1", "status"}, true},
		{status("b1", "rex-nest"), AgentEvent{}, false},    // a board's own report
		{status("me", "claude-code"), AgentEvent{}, false}, // this board's block
		{`{"payload":{"event":{"type":"block_event","payload":{"block_id":"b2","name":"program_status_removed"}}}}`, AgentEvent{"b2", "removed"}, true},
		{`{"payload":{"event":{"type":"block_closed","payload":{"block_id":"b3"}}}}`, AgentEvent{"b3", "closed"}, true},
		{`{"payload":{"event":{"type":"client_connected"}}}`, AgentEvent{}, false},
		{`not json`, AgentEvent{}, false},
	}
	for _, tc := range cases {
		got, ok := parseEvent([]byte(tc.line), "me")
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: got %+v %v, want %+v %v", tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

func TestReadScreen(t *testing.T) {
	s := readScreen("claude-code", "hello\n❯ fix the cart totals\n※ recap: Done with tests. Next: open the PR #123\n", func(string) []string { return []string{"shop#1", "shop#1"} })
	if s.Prompt != "fix the cart totals" || s.Next != "open the PR #123" || len(s.Mentions) != 1 || len(s.Numbers) != 1 || s.Numbers[0] != 123 {
		t.Errorf("screen = %+v", s)
	}
}

func TestReadScreenOtherAgent(t *testing.T) {
	s := readScreen("other-agent", "❯ fix the cart totals\n※ recap: Next: open the PR #123\n", nil)
	if s.Prompt != "" || s.Recap != "" || s.Next != "" || len(s.Numbers) != 1 || s.Numbers[0] != 123 {
		t.Errorf("screen = %+v", s)
	}
}
