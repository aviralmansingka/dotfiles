package relocate

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/transfer"
)

type bucket struct {
	mu   sync.Mutex
	held map[string][]byte
	fail error
}

func (b *bucket) Put(_ context.Context, sha string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail != nil {
		return b.fail
	}
	b.held[sha] = data
	return blob.Check(sha, data)
}

func (b *bucket) Get(_ context.Context, sha string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if data, ok := b.held[sha]; ok {
		return data, nil
	}
	return nil, bus.ErrNotFound
}

func (b *bucket) Size(ctx context.Context, sha string) (int64, error) {
	data, err := b.Get(ctx, sha)
	return int64(len(data)), err
}

func (b *bucket) Presign(string, string, time.Duration) (string, http.Header, error) {
	return "", nil, nil
}

const everyTable = `
INSERT INTO presence VALUES ('ana/captain', '2026-12-01T00:00:00.000000000Z');
INSERT INTO heartbeats VALUES ('run-1', '2026-12-01T00:00:00.123456789Z');
INSERT INTO typing VALUES ('ana', 'general', 0, '2026-12-01T00:00:00.000000000Z');
INSERT INTO read_positions VALUES ('ana', 'general', 1, '2026-12-01T00:00:00.000000000Z');
INSERT INTO slack_links VALUES (1, 'C1', '1.2', 'slack');
INSERT INTO slack_cursor VALUES (1, 4);
INSERT INTO sync_links VALUES ('github', 'o/r#1', 1, 'remote');
INSERT INTO sync_cursors VALUES ('github', 'since', 'x');
INSERT INTO unfurls VALUES ('https://a.example', '{}', '2026-12-01T00:00:00.000000000Z');
INSERT INTO unfurl_hidden VALUES (1, 'ana', '2026-12-01T00:00:00.000000000Z');
INSERT INTO dispatch_floor(id, message, reports) VALUES (1, 0, 1);
INSERT INTO dispatch_jobs(id, actor, thread, message, state, not_before, lease_until, note, created_at)
	VALUES (9, 'ana/captain', 0, 1, 'done', '2026-12-01T00:00:00.000000000Z', NULL, 'replied', '2026-12-01T00:00:00.000000000Z');
INSERT INTO dispatch_sessions VALUES ('ana/captain', 0, 'pi', 's-1', 1, '2026-12-01T00:00:00.000000000Z', '');
INSERT INTO delegations(id, sender, recipient, source, delivery, receipt, mission, channel, state, created_at)
	VALUES (5, 'ana/commander', 'ana/captain', 1, 2, 3, 'dotfiles/demo', 'm/dotfiles/demo', 'acknowledged', '2026-12-01T00:00:00.000000000Z');
INSERT INTO reports(id, commander, sender, message, event, project, mission, state, batch, posted, created_at)
	VALUES (6, 'ana/commander', 'ana/captain', 1, 'succeeded', 'battlefront', 'dotfiles/demo', 'filed', 6, 2, '2026-12-01T00:00:00.000000000Z');
INSERT INTO credentials VALUES ('linear', 'sealed', 3, '2026-12-01T00:00:00.000000000Z');
INSERT INTO mission_repos VALUES ('dotfiles', 'repo-dotfiles', '{}', '');
INSERT INTO mission_checkouts VALUES ('dotfiles', 'homelab', '/srv/dotfiles');
INSERT INTO mission_projects VALUES ('battlefront', 'dotfiles', '');
INSERT INTO thread_holders VALUES (1, 'ana/captain');
INSERT INTO usage_turns VALUES ('pi/s-1/1', 'ana/captain', '', '2026-12-01T00:00:00.000000000Z', '2026-12-01T00:01:00.000000000Z', '{}');
INSERT INTO memory_notes(owner, project, kind, text, source, author, created_at) VALUES ('ana', 'battlefront', 'rule', 'Record every PR.', 1, 'ana/commander', '2026-12-01T00:00:00.000000000Z');
INSERT INTO labels SELECT 1, 'blocked', 'true' WHERE NOT EXISTS (SELECT 1 FROM labels);
UPDATE messages SET text = 'log ' || char(0) || ' end' WHERE id = 2;
`

type lab struct {
	dir, path string
	store     *sqlitebus.Store
	evidence  []byte
	mover     *Mover
	target    *pgbus.Store
	bucket    *bucket
}

func newLab(t *testing.T) *lab {
	t.Helper()
	dsn := pgbus.ScratchURL(t)
	ctx := context.Background()
	l := &lab{dir: t.TempDir(), evidence: []byte("tape frames\n"), bucket: &bucket{held: map[string][]byte{}}}
	l.path = filepath.Join(l.dir, "bus.db")
	files := blobstore.Dir(l.path + ".files")
	var err error
	if l.store, err = sqlitebus.Open(ctx, l.path, files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.store.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(l.store.RegisterActor(ctx, "ana/captain", ""))
	root, err := l.store.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "look @ana/captain", Mentions: []string{"ana/captain"}, IdempotencyKey: "k1",
		Attachments: []bus.AttachmentInput{{Name: "boot.log", Data: []byte("boot ok\n")}}})
	must(err)
	_, err = l.store.Post(ctx, bus.PostInput{Re: root.Message.ID, Author: "ana/captain", Text: "seen"})
	must(err)
	gone, err := l.store.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "last"})
	must(err)
	_, err = l.store.Delete(ctx, "ana", gone.Message.ID)
	must(err)
	_, err = l.store.React(ctx, "ana", root.Message.ID, "eyes", false)
	must(err)
	_, err = l.store.Schedule(ctx, bus.ScheduleInput{Author: "ana", Channel: "general", Text: "standup", At: time.Now().Add(time.Hour)})
	must(err)

	state, err := statefs.Open(l.dir)
	must(err)
	kept, _ := state.Path("dotfiles", "clones-tab", "artifacts", "001", "demo.gif")
	must(os.MkdirAll(filepath.Dir(kept), 0o700))
	must(os.WriteFile(kept, l.evidence, 0o600))
	m := mission.Mission{ID: "m-1", Repo: "dotfiles", Slug: "clones-tab"}
	st := mission.StateFor(m, "sha256:spec")
	st.Attempts = []mission.Attempt{{ID: "run-1", Artifact: "artifacts/001/demo.gif", ArtifactHash: mission.Digest(l.evidence),
		Evidence: []mission.Evidence{{Path: "artifacts/001/gone.gif", Hash: mission.Digest([]byte("gone"))}}}}
	doc, err := missions.Encode(mission.Record{Handle: "dotfiles/clones-tab", Mission: m, State: st})
	must(err)
	must(l.store.CreateMission(ctx, doc, []missions.Outbound{{Event: mission.PendingSync{ID: "e1"}}}))
	raw, err := sql.Open("sqlite", "file:"+l.path)
	must(err)
	_, err = raw.Exec(everyTable)
	must(err)
	must(raw.Close())

	l.target, err = pgbus.Open(ctx, dsn, blobstore.Dir(t.TempDir()), l.bucket)
	must(err)
	t.Cleanup(func() { l.target.Close() })
	l.mover = &Mover{Source: l.store, Files: files, State: state, Target: l.target, Bucket: l.bucket, To: "postgres://db.example/mission"}
	return l
}

func TestEverythingMovesWithItsIdsAndFiles(t *testing.T) {
	l, ctx := newLab(t), context.Background()
	want, err := l.store.Read(ctx, bus.ReadFilter{Channel: "general"})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := l.store.Missions(ctx, missions.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := l.mover.Run(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for table, n := range rep.Rows {
		if n == 0 && table != "mission_journal" {
			t.Errorf("the fixture has no row in %s", table)
		}
	}
	if rep.Cleaned != 1 || rep.Uploaded != 2 || len(rep.Lost) != 1 || !strings.Contains(rep.Lost[0].From, "gone.gif") {
		t.Fatalf("report %+v", rep)
	}
	got, err := l.target.Read(ctx, bus.ReadFilter{Channel: "general"})
	if err != nil || len(got) != len(want) {
		t.Fatalf("%d messages, want %d: %v", len(got), len(want), err)
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].Re != want[i].Re || got[i].Text != strings.ReplaceAll(want[i].Text, "\x00", "") ||
			!got[i].CreatedAt.Equal(want[i].CreatedAt.Truncate(time.Microsecond)) || !reflect.DeepEqual(got[i].Attachments, want[i].Attachments) {
			t.Errorf("message %d: got %+v want %+v", i, got[i], want[i])
		}
	}
	moved, err := l.target.Missions(ctx, missions.Filter{})
	if err != nil || len(moved) != 1 || moved[0].State != docs[0].State {
		t.Fatalf("missions %+v, %v", moved, err)
	}
	if string(l.bucket.held[blob.Sum(l.evidence)]) != string(l.evidence) {
		t.Fatal("mission evidence did not reach the bucket")
	}
	next, err := l.target.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "first on Postgres"})
	if err != nil || next.Message.ID != 4 {
		t.Fatalf("the next id is %d, %v", next.Message.ID, err)
	}
	backup, err := sqlitebus.Open(ctx, rep.Backup, blobstore.Dir(l.path+".files"))
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if head, err := backup.Head(ctx); err != nil || head != 3 {
		t.Fatalf("backup head %d, %v", head, err)
	}
}

func TestTheOldBusRefusesEveryoneAfterTheMove(t *testing.T) {
	l, ctx := newLab(t), context.Background()
	if _, err := l.mover.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := l.store.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "lost?"}); err == nil || !strings.Contains(err.Error(), "just mission-remote") {
		t.Fatalf("a program that still had the old bus open wrote to it: %v", err)
	}
	if _, err := sqlitebus.Open(ctx, l.path, blobstore.Dir(l.path+".files")); !errors.Is(err, bus.ErrMoved) || !strings.Contains(err.Error(), "db.example") {
		t.Fatalf("the old bus opened: %v", err)
	}
}

func TestARehearsalChangesNothing(t *testing.T) {
	l, ctx := newLab(t), context.Background()
	rep, err := l.mover.Run(ctx, true)
	if err != nil || rep.Rows["messages"] != 3 || rep.Files != 2 || rep.Uploaded != 0 || rep.Backup != "" {
		t.Fatalf("%+v, %v", rep, err)
	}
	if head, err := l.target.Head(ctx); err != nil || head != 0 || len(l.bucket.held) != 0 {
		t.Fatalf("the rehearsal left head %d and %d files: %v", head, len(l.bucket.held), err)
	}
	if _, err := l.store.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "still here"}); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedUploadLeavesBothSidesAlone(t *testing.T) {
	l, ctx := newLab(t), context.Background()
	l.bucket.fail = errors.New("R2 said no")
	if _, err := l.mover.Run(ctx, false); err == nil || !strings.Contains(err.Error(), "R2 said no") {
		t.Fatal(err)
	}
	if head, err := l.target.Head(ctx); err != nil || head != 0 {
		t.Fatalf("head %d, %v", head, err)
	}
	l.bucket.fail = nil
	if _, err := l.mover.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
}

func TestAnInterruptedMoveFinishesAndAUsedTargetIsRefused(t *testing.T) {
	l, ctx := newLab(t), context.Background()
	tables := func() (err error) {
		_, err = l.store.Relocate(ctx, "", func(all []transfer.Table) error {
			_, err := l.target.Load(ctx, all, false)
			return err
		})
		return err
	}
	if err := tables(); err != nil {
		t.Fatal(err)
	}
	rep, err := l.mover.Run(ctx, false)
	if err != nil || !rep.Present {
		t.Fatalf("a rerun over an identical copy: %+v, %v", rep, err)
	}

	used := newLab(t)
	if _, err := used.target.Post(ctx, bus.PostInput{Channel: "general", Author: "bo", Text: "already in use"}); err != nil {
		t.Fatal(err)
	}
	if _, err := used.mover.Run(ctx, false); !errors.Is(err, bus.ErrInvalid) || !strings.Contains(err.Error(), "nothing was copied") {
		t.Fatalf("a used target: %v", err)
	}
	if _, err := used.store.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "still the bus"}); err != nil {
		t.Fatal(err)
	}
}
