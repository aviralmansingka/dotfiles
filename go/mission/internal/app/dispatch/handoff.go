package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"mission.local/prototype/internal/app/dispatch/brief"
	"mission.local/prototype/internal/app/memory"
	"mission.local/prototype/internal/ports/bus"
)

type handoff struct {
	*Dispatcher
	job bus.DispatchJob
}

func (d handoff) seat(ctx context.Context, channel string, w Wake) error {
	if waiting, err := d.unread(ctx); err != nil || !waiting {
		return err
	}
	rctx, stop := d.beating(ctx, d.job, channel)
	defer stop()
	if err := d.Panes.Wake(d.job.Actor, w); err != nil {
		return err
	}
	return d.pickedUp(rctx, func() (bool, error) { return d.unread(ctx) })
}

func (d handoff) unread(ctx context.Context) (bool, error) {
	got, err := d.store.Inbox(ctx, bus.InboxQuery{Actor: d.job.Actor, UnreadOnly: true, After: d.job.Message - 1, Limit: 1})
	return len(got) == 1 && got[0].Message.ID == d.job.Message, err
}

func (d handoff) pickedUp(ctx context.Context, waiting func() (bool, error)) error {
	for deadline := time.Now().Add(d.pickup); time.Now().Before(deadline); sleep(ctx, d.tick) {
		if still, err := waiting(); err == nil && !still {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return fmt.Errorf("its Rex pane did not pick up the message within %s", d.pickup)
}

func (d handoff) hail(ctx context.Context, thread []bus.Message, m bus.Message, cwd string) error {
	if waiting, err := d.unread(ctx); err != nil || !waiting {
		return err
	}
	at := brief.Lands(d.job, m, thread)
	rctx, stop := d.beating(ctx, at, m.Channel)
	defer stop()
	tab, err := d.Cody.Hail(m.Channel, cwd)
	if err != nil {
		return err
	}
	sess, err := d.store.DispatchSession(ctx, d.job.Actor, conversation(d.job))
	if err != nil || sess.Session != tab.Session {
		sess.LastMessage = 0
	}
	if err := d.deliver(rctx, tab, Letter{Message: m, InChat: at.Thread == 0, Context: brief.SoFar(d.job, thread, m, sess.LastMessage), Memory: d.recall(ctx, m.Channel, cwd).Text}); err != nil {
		return err
	}
	return d.insist(d.job, "session", func(ctx context.Context) error {
		return d.store.SetDispatchSession(ctx, bus.DispatchSession{Actor: d.job.Actor, Thread: conversation(d.job), Harness: "pi", Session: tab.Session, LastMessage: m.ID})
	})
}

func (d handoff) deliver(ctx context.Context, tab Tab, l Letter) error {
	name := strconv.FormatInt(l.Message.ID, 10)
	if l.Report != 0 {
		name += "-" + strconv.FormatInt(l.Report, 10)
	}
	file := filepath.Join(tab.Spool, name+".json")
	if err := post(file, l); err != nil {
		return err
	}
	err := d.pickedUp(ctx, func() (bool, error) {
		_, err := os.Stat(file)
		return !errors.Is(err, os.ErrNotExist), nil
	})
	if err != nil {
		os.Remove(file)
	}
	return err
}

func (d handoff) recall(ctx context.Context, channel, cwd string) memory.Recalled {
	if d.Memory == nil || !bus.IsCommander(d.job.Actor) {
		return memory.Recalled{}
	}
	known, err := d.Memory.Recall(ctx, d.job.Actor, channel, cwd)
	if err != nil {
		d.logf("job %d: memory: %v", d.job.ID, err)
	}
	return known
}
