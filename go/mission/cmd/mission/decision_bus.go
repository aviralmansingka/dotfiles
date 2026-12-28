package main

import (
	"cmp"
	"context"
	"fmt"
	"os"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/holotable"
)

func statePath(a Args) string {
	if p := cmp.Or(a.Get("state-dir"), os.Getenv("MISSION_STATE")); p != "" {
		return p
	}
	p, err := statefs.DefaultRoot()
	if err != nil {
		return "~/.local/state/mission"
	}
	return p
}

type decisionBus struct {
	bus.Store
	Args Args
}

func (b decisionBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	result, handled, err := review.DecisionReply(ctx, b.Store, in, nil, func() (review.Records, error) {
		return openLedger(statePath(b.Args), "mission "+b.Args.At(0))
	})
	if handled || err != nil {
		return result, err
	}
	return b.Store.Post(ctx, in)
}

// Attachment passes the holotable's gf and ya through to the store.
func (b decisionBus) Attachment(ctx context.Context, ref string) (bus.Attachment, string, error) {
	if s, ok := b.Store.(holotable.AttachmentStore); ok {
		return s.Attachment(ctx, ref)
	}
	return bus.Attachment{}, "", fmt.Errorf("%w: this store keeps no attachment bytes", bus.ErrNotFound)
}

func (b decisionBus) HideUnfurls(ctx context.Context, actor string, id int64) error {
	if h, ok := b.Store.(bus.UnfurlHider); ok {
		return h.HideUnfurls(ctx, actor, id)
	}
	return fmt.Errorf("%w: this store keeps no link previews", bus.ErrNotFound)
}

func (b decisionBus) HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error) {
	if h, ok := b.Store.(bus.UnfurlHider); ok {
		return h.HiddenUnfurls(ctx, ids)
	}
	return map[int64]bool{}, nil
}

func (b decisionBus) SaveBlob(ctx context.Context, data []byte) (string, error) {
	if bl, ok := b.Store.(bus.Blobs); ok {
		return bl.SaveBlob(ctx, data)
	}
	return "", fmt.Errorf("%w: this store keeps no blobs", bus.ErrNotFound)
}

func (b decisionBus) ServerSendsDue() bool {
	d, ok := b.Store.(bus.DueSender)
	return ok && d.ServerSendsDue()
}

func (b decisionBus) BlobPath(sha string) string {
	if bl, ok := b.Store.(bus.Blobs); ok {
		return bl.BlobPath(sha)
	}
	return ""
}

func (b decisionBus) ArchiveChannel(ctx context.Context, actor, path string, archived bool) error {
	a, ok := b.Store.(bus.Archiver)
	if !ok {
		return fmt.Errorf("%w: this bus cannot archive channels", bus.ErrInvalid)
	}
	return a.ArchiveChannel(ctx, actor, path, archived)
}
