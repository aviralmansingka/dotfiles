package dispatch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeCody struct {
	tab      Tab
	channels []string
}

func (c *fakeCody) Hail(channel, cwd string) (Tab, error) {
	c.channels = append(c.channels, channel)
	return c.tab, nil
}

func (c *fakeCody) reads(t *testing.T, letters chan<- Letter) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for ctx.Err() == nil {
			files, _ := filepath.Glob(filepath.Join(c.tab.Spool, "*.json"))
			for _, file := range files {
				var l Letter
				b, _ := os.ReadFile(file)
				if json.Unmarshal(b, &l) == nil && os.Remove(file) == nil {
					letters <- l
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

func TestDispatchHandsTheCommandersMessagesToItsTab(t *testing.T) {
	f := newDispatchFixture(t, "commander", "trooper-demo-1")
	cody := &fakeCody{tab: Tab{Spool: filepath.Join(t.TempDir(), "spool"), Session: "/s/commander.jsonl"}}
	letters := make(chan Letter, 4)
	cody.reads(t, letters)
	f.cody = cody
	root := f.post("aviral/trooper-demo-1", "m/sandbox/smoke", "the build is red", false)
	first := f.say(strconv.FormatInt(root.ID, 10), "@commander why?")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	l := <-letters
	if l.Message.ID != first.ID || !strings.Contains(l.Context, "the build is red") || cody.channels[0] != "m/sandbox/smoke" {
		t.Fatalf("letter = %+v from %v", l, cody.channels)
	}
	if len(f.runs()) != 0 || len(f.replies(root.ID)) != 0 {
		t.Fatal("dispatch answered for the commander")
	}
	_, err := f.store.MarkRead(context.Background(), "aviral/commander", []int64{first.ID})
	must(t, err)
	f.say(strconv.FormatInt(root.ID, 10), "@commander and now?")
	f.once()
	if l = <-letters; strings.Contains(l.Context, "the build is red") {
		t.Fatalf("the commander hears the thread twice: %+v", l)
	}
}

func TestDispatchTakesBackALetterNobodyReads(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	cody := &fakeCody{tab: Tab{Spool: t.TempDir(), Session: "/s/commander.jsonl"}}
	f.cody = cody
	m := f.say("general", "@commander hello?")
	jobs, replies := f.once(), f.replies(m.ID)
	if len(jobs) != 1 || jobs[0].State != "failed" || len(replies) != 1 || !strings.Contains(replies[0].Text, "did not pick up the message") {
		t.Fatalf("jobs = %+v, replies = %+v", jobs, replies)
	}
	if left, _ := os.ReadDir(cody.tab.Spool); len(left) != 0 {
		t.Fatalf("the letter waits for the next commander: %v", left)
	}
}
