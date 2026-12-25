package dispatch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/ports/bus"
)

func TestEachMachineAnswersForItsOwnRepos(t *testing.T) {
	f := newDispatchFixture(t, "commander", "captain-new")
	srv := httptest.NewServer(&httpbus.Handler{Backend: f.store, Tokens: map[string]string{"aviral": "token"}})
	t.Cleanup(srv.Close)
	homes := map[string]string{"m/vault/notes": "devbox", "m/dotfiles/bar": "lab"}
	unlaunched := map[string]Wake{"aviral/captain-new": {Harness: "pi", Cwd: realDir(t), Machine: "devbox"}}
	lab := New(f.store, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	lab.Crew = fakeCrew{here: "lab", homes: homes, wakes: unlaunched}
	cfg := f.cfg
	cfg.HomedOnly = true
	remote := &httpbus.Client{Base: srv.URL, Token: "token", HTTP: http.DefaultClient, Cache: blobstore.Dir(t.TempDir())}
	devbox := New(remote, cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	devbox.Crew = fakeCrew{here: "devbox", homes: homes, wakes: unlaunched}

	tags := map[string]bus.Message{}
	for _, channel := range []string{"general", "m/vault/notes", "m/dotfiles/bar", "m/mohzi/loose"} {
		tags[channel] = f.say(channel, "@commander what's running?")
	}
	f.say("m/vault/notes", "@captain-new ready?")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	run := func(d *Dispatcher) map[string]int {
		must(t, d.Run(ctx, true))
		jobs, err := d.Jobs(ctx)
		must(t, err)
		answered := map[string]int{}
		for _, j := range jobs {
			m, err := f.store.Read(ctx, bus.ReadFilter{After: j.Message - 1, Before: j.Message + 1})
			must(t, err)
			answered[m[0].Channel]++
		}
		return answered
	}
	if got := run(devbox); len(got) != 1 || got["m/vault/notes"] != 2 {
		t.Fatalf("the dev box answered %v, want only its own repo", got)
	}
	if got := run(lab); len(got) != 3 || got["general"] != 1 || got["m/dotfiles/bar"] != 1 || got["m/mohzi/loose"] != 1 {
		t.Fatalf("the lab answered %v, want its repo and all that names no machine", got)
	}
	for channel, tag := range tags {
		if n := len(f.replies(tag.ID)); n != 1 {
			t.Fatalf("%s got %d replies", channel, n)
		}
	}
}
