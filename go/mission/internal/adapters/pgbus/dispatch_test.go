package pgbus

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestDispatchRecordsVerifiedDelegations(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunDelegation(t, s, s, s)
}

func TestReportsAreQueuedAndFiledOnce(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunReports(t, s, s, s, s)
}

func TestOldDispatchJobsKeepTheirOutcomeAsANote(t *testing.T) {
	dsn := ScratchURL(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rename := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "RENAME COLUMN error TO note") })
	if rename < 0 {
		t.Fatal("no migration renames dispatch_jobs.error to note")
	}
	for i, q := range append([]string{schemaVersionTable}, migrations[:rename]...) {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if _, err := db.ExecContext(ctx, `INSERT INTO schema_version VALUES ($1, now())`, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO actors VALUES ('ana', '', now(), now());
INSERT INTO channels VALUES ('commander', false, 'ana', now());
INSERT INTO messages(channel, author, text, created_at) VALUES ('commander', 'ana', '@cody hi', now());
INSERT INTO dispatch_jobs(actor, thread, message, state, tries, not_before, error, created_at)
SELECT 'ana/cody', id, id, 'done', 1, now(), 'replied #3 with pi in 15.729s', now() FROM messages;`); err != nil {
		t.Fatal(err)
	}
	jobs, err := open(t, dsn).DispatchJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].State != "done" || jobs[0].Note != "replied #3 with pi in 15.729s" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
}
