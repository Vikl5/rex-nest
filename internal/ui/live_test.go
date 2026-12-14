package ui

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Vikl5/rex-nest/internal/config"
	"github.com/Vikl5/rex-nest/internal/model"
)

func data(tone model.Tone, next string) *model.Data {
	return &model.Data{Raw: &model.Raw{}, Tickets: []*model.Ticket{{Key: "SHOP-1", Tone: tone, Next: next}}}
}

// notified runs b.notify(prev) with b.data set to d and returns what it wrote.
func notified(t *testing.T, b *board, prev, d *model.Data) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	b.data = d
	b.notify(prev)
	os.Stdout = stdout
	w.Close()
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestNotifyOnce(t *testing.T) {
	b := &board{cfg: &config.Config{CacheDir: t.TempDir()}}
	conflicts := data(model.ToneBroken, "Resolve merge conflicts on shop-api #7")
	open := data(model.ToneWaiting, "shop-api #7 is open")

	if out := notified(t, b, open, conflicts); !strings.Contains(out, "SHOP-1: Resolve merge conflicts") {
		t.Fatalf("a new conflict should notify, got %q", out)
	}
	if out := notified(t, b, conflicts, conflicts); out != "" {
		t.Errorf("an unchanged conflict notified again: %q", out)
	}
	notified(t, b, conflicts, open)
	if out := notified(t, b, open, conflicts); out != "" {
		t.Errorf("a conflict that came back notified again: %q", out)
	}
	failing := data(model.ToneBroken, "Fix failing checks on shop-api #7")
	if out := notified(t, b, open, failing); !strings.Contains(out, "Fix failing checks") {
		t.Errorf("a new problem should notify, got %q", out)
	}

	// Another board shares what was sent.
	other := &board{cfg: b.cfg}
	if out := notified(t, other, open, conflicts); out != "" {
		t.Errorf("another board notified the same conflict: %q", out)
	}
}

func TestNotifyNotOnFirstSight(t *testing.T) {
	b := &board{cfg: &config.Config{CacheDir: t.TempDir()}}
	conflicts := data(model.ToneBroken, "Resolve merge conflicts on shop-api #7")
	if out := notified(t, b, conflicts, conflicts); out != "" {
		t.Errorf("a state the board already showed notified: %q", out)
	}
}
