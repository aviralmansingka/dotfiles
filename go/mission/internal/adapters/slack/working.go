package slack

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"

	"mission.local/prototype/internal/ports/bus"
)

const (
	workingStatus   = "is thinking…"
	workingReaction = "eyes"
)

type workKey struct{ channel, thread string }

type workShown struct {
	status bool
	ts     string
}

var icons = []string{"robot_face", "alien", "space_invader", "crystal_ball", "rocket", "satellite", "owl", "fox_face",
	"octopus", "unicorn_face", "dragon_face", "bee", "whale", "turtle", "gear", "zap"}

func Icon(actor string) string {
	h := fnv.New32a()
	h.Write([]byte(actor))
	return ":" + icons[h.Sum32()%uint32(len(icons))] + ":"
}

func (b *Bridge) marking(channel, ts, name string) bool {
	if name != workingReaction {
		return false
	}
	for k, w := range b.working {
		if k.channel == channel && !w.status && w.ts == ts {
			return true
		}
	}
	return false
}

func (b *Bridge) busy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.working) > 0
}

func (b *Bridge) Working(ctx context.Context) error {
	typers, err := b.Store.Typers(ctx)
	if err != nil {
		return err
	}
	channels := invert(b.Config.Channels)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.working == nil {
		b.working = map[workKey]workShown{}
	}
	want := map[workKey]string{}
	for _, t := range typers {
		channel, mapped := channels[t.Channel]
		if !mapped || !bus.IsAgent(t.Actor) || b.slackSide(t.Actor) {
			continue
		}
		if t.Thread == 0 {
			if !bus.InConversation(t.Actor, t.Channel, 0) {
				continue
			}
			ts, err := b.lastPerson(ctx, t.Channel, channel)
			if err != nil {
				return err
			}
			if ts != "" {
				want[workKey{channel, ""}] = ts
			}
			continue
		}
		root, err := b.Store.SlackLinkByMessage(ctx, t.Thread)
		if errors.Is(err, bus.ErrNotFound) || (err == nil && root.Channel != channel) {
			continue
		}
		if err != nil {
			return err
		}
		k := workKey{channel, root.TS}
		if _, seen := want[k]; seen {
			continue
		}
		if _, shown := b.working[k]; shown {
			want[k] = ""
			continue
		}
		if want[k], err = b.trigger(ctx, t.Thread, root.TS); err != nil {
			return err
		}
	}
	var errs []error
	for k, w := range b.working {
		if _, keep := want[k]; keep {
			continue
		}
		delete(b.working, k)
		if w.status {
			errs = append(errs, b.API.SetStatus(ctx, k.channel, k.thread, ""))
		} else {
			errs = append(errs, b.unmark(ctx, k.channel, w.ts))
		}
	}
	for k, ts := range want {
		if w, shown := b.working[k]; shown && (w.status || ts == "" || w.ts == ts) {
			continue
		} else if shown {
			errs = append(errs, b.unmark(ctx, k.channel, w.ts))
		}
		if b.Assistant && k.thread != "" {
			err := b.API.SetStatus(ctx, k.channel, k.thread, workingStatus)
			if err == nil {
				b.working[k] = workShown{status: true}
				continue
			}
			b.Assistant = false
			b.report(fmt.Errorf("slack assistant.threads.setStatus: %w; showing work with :%s: instead", err, workingReaction))
		}
		if err := b.API.AddReaction(ctx, k.channel, ts, workingReaction); err != nil {
			errs = append(errs, err)
			continue
		}
		b.working[k] = workShown{ts: ts}
	}
	return errors.Join(errs...)
}

func (b *Bridge) trigger(ctx context.Context, root int64, rootTS string) (string, error) {
	thread, err := b.Store.Read(ctx, bus.ReadFilter{Thread: root})
	if err != nil {
		return "", err
	}
	for i := len(thread) - 1; i >= 0; i-- {
		link, err := b.Store.SlackLinkByMessage(ctx, thread[i].ID)
		if err == nil && link.Origin == bus.SlackOriginSlack {
			return link.TS, nil
		}
		if err != nil && !errors.Is(err, bus.ErrNotFound) {
			return "", err
		}
	}
	return rootTS, nil
}

func (b *Bridge) lastPerson(ctx context.Context, busChannel, channel string) (string, error) {
	top, err := b.Store.Read(ctx, bus.ReadFilter{Channel: busChannel, Before: math.MaxInt64, Limit: 20})
	if err != nil {
		return "", err
	}
	for i := len(top) - 1; i >= 0; i-- {
		if top[i].Re != 0 || bus.IsAgent(top[i].Author) {
			continue
		}
		link, err := b.Store.SlackLinkByMessage(ctx, top[i].ID)
		if errors.Is(err, bus.ErrNotFound) || (err == nil && link.Channel != channel) {
			continue
		}
		return link.TS, err
	}
	return "", nil
}

func (b *Bridge) unmark(ctx context.Context, channel, ts string) error {
	link, err := b.Store.SlackLinkByTS(ctx, channel, ts)
	if err == nil {
		var msg bus.Message
		if msg, err = b.message(ctx, link.Message); err == nil {
			return b.mirrorReactions(ctx, msg, link)
		}
	}
	if err != nil && !errors.Is(err, bus.ErrNotFound) {
		return err
	}
	return b.API.RemoveReaction(ctx, channel, ts, workingReaction)
}
