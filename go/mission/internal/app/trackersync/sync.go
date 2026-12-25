package trackersync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

type Commands interface {
	Adopt(m mission.Mission, t mission.Ticket, closed []string, event mission.PendingSync) error
	Redefine(handle string, next mission.Mission, revision int) error
	Decide(handle, checkpoint string, ruling mission.Ruling, note, actor string) error
}

type Closer interface {
	PassClosed(handle string, closed []string) error
	Complete(handle, note string) error
	Cancel(handle, note string) error
}

type Sync struct {
	Missions missions.Missions
	Outbox   missions.Outbox
	Repos    missions.Repos
	Specs    func(mission.Repo) (missions.Specs, error)
	Commands Commands
	Closer   Closer
	Actor    func(tracker, login string) string
	Owner    string
	Lease    time.Duration
	Blobs    blob.Store
	Report   func(error)
}

const briefLimit = 4 << 10

func (s *Sync) brief(ctx context.Context) func(mission.Attempt) string {
	return func(a mission.Attempt) string {
		sha, ok := strings.CutPrefix(a.ArtifactHash, "sha256:")
		if s.Blobs == nil || !a.Briefing || !ok || !blob.ValidSHA(sha) {
			return ""
		}
		p, err := s.Blobs.Path(ctx, sha)
		if err != nil {
			return ""
		}
		f, err := os.Open(p)
		if err != nil {
			return ""
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 64<<10))
		if err != nil {
			return ""
		}
		b := ledger.ParseBriefing(string(data))
		text := cmp.Or(b.Sections["summary"], b.Sections["outcome"], b.Text)
		if len(text) > briefLimit {
			text = strings.ToValidUTF8(text[:briefLimit], "") + "…"
		}
		return text
	}
}

const defineKind = "define"

func (s *Sync) report(err error) {
	if err != nil && s.Report != nil {
		s.Report(err)
	}
}

func decode(d missions.Doc) (mission.Record, error) {
	r, err := missions.Decode(d)
	if err != nil {
		return r, err
	}
	mission.NormalizeMission(&r.Mission)
	mission.MigrateState(r.Mission, &r.State)
	return r, nil
}

func (s *Sync) tracker(ctx context.Context, slug string) (mission.Repo, missions.Specs, error) {
	repo, err := s.Repos.MissionRepo(ctx, slug)
	if err != nil {
		return repo, nil, err
	}
	if repo.Tracker != "github" && repo.Tracker != "linear" {
		return repo, nil, nil
	}
	specs, err := s.specs(ctx, repo)
	return repo, specs, err
}

type readOnly struct{ missions.Specs }

func (readOnly) Publish(_ context.Context, s missions.Spec, t *mission.Ticket) (mission.Ticket, error) {
	if t == nil {
		return mission.Ticket{}, fmt.Errorf("%s: its tracker is read-only", s.Handle)
	}
	return *t, nil
}

func (readOnly) Project(context.Context, mission.Ticket, missions.View) error { return nil }

func (s *Sync) specs(ctx context.Context, repo mission.Repo) (missions.Specs, error) {
	repos, err := s.Repos.MissionRepos(ctx)
	if err != nil {
		return nil, err
	}
	specs, err := s.Specs(repo)
	if err == nil && specs != nil && slices.ContainsFunc(repos, func(r mission.Repo) bool { return r.ReadOnly && target(r) == target(repo) }) {
		return readOnly{specs}, nil
	}
	return specs, err
}

func backoff(tries int) time.Duration {
	d := time.Minute
	for i := 1; i < tries && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

func (s *Sync) Drain(ctx context.Context, limit int) (int, error) {
	lease := s.Lease
	if lease == 0 {
		lease = 2 * time.Minute
	}
	claimed, err := s.Outbox.ClaimOutbox(ctx, limit, lease)
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, o := range claimed {
		if err := s.push(ctx, o.Handle); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", o.Handle, err))
			errs = append(errs, s.Outbox.RetryOutbox(ctx, o.Handle, o.Event.ID, time.Now().Add(backoff(o.Tries)), err.Error()))
		}
	}
	return len(claimed), errors.Join(errs...)
}

func (s *Sync) Push(ctx context.Context, handle string) error {
	q, err := s.Outbox.Outbox(ctx, handle)
	if err != nil || len(q) == 0 {
		return err
	}
	if err := s.push(ctx, handle); errors.Is(err, missions.ErrNoLogin) {
		return nil
	} else if err != nil {
		return errors.Join(err, s.Outbox.RetryOutbox(ctx, handle, q[0].Event.ID, time.Now().Add(backoff(q[0].Tries+1)), err.Error()))
	}
	return nil
}

func (s *Sync) push(ctx context.Context, handle string) error {
	q, err := s.Outbox.Outbox(ctx, handle)
	if err != nil {
		return err
	}
	d, err := s.Missions.Mission(ctx, handle)
	if err != nil {
		return err
	}
	r, err := decode(d)
	if err != nil {
		return err
	}
	repo, specs, err := s.tracker(ctx, r.Mission.Repo)
	if err != nil {
		return err
	}
	if _, quiet := specs.(readOnly); quiet || specs == nil {
		return s.ack(ctx, handle, q, nil)
	}
	ticket := d.Ticket
	if ticket != nil && ticket.Tracker != repo.Tracker {
		ticket = nil
	}
	defined := hasDefine(q)
	publish := ticket == nil || defined
	if publish && ticket != nil {
		snap, err := specs.Fetch(ctx, *ticket, time.Time{})
		if err != nil {
			return err
		}
		next, _ := edited(snap, r.Mission)
		switch judge(*ticket, r.Mission, next, defined) {
		case inStep:
			if err := (desk{specs}).settled(ctx, ticket, matchAgain); err != nil {
				return err
			}
		case takeTracker:
			publish = false
		case conflicting:
			publish = r.State.Status.Finished()
			if !publish {
				if err := (desk{specs}).mark(ctx, ticket, r.Mission, next); err != nil {
					return err
				}
			}
		}
	}
	if publish {
		t, err := (desk{specs}).publish(ctx, handle, r.Mission, ticket)
		if err != nil {
			return err
		}
		ticket = &t
	}
	now, err := specs.Fetch(ctx, *ticket, time.Time{})
	if err != nil {
		return err
	}
	ticket.Project = now.Project
	view := View(r, s.brief(ctx))
	view.Items = slices.DeleteFunc(view.Items, func(v missions.ItemView) bool { return !v.Closed && closedByHand(now, v.Key) })
	if ticket.Conflict != nil {
		missing := func(key string) bool { _, ok := now.Item(key); return !ok }
		view.Items = slices.DeleteFunc(view.Items, func(v missions.ItemView) bool { return missing(v.Key) })
		view.Notes = slices.DeleteFunc(view.Notes, func(n missions.Note) bool { return missing(n.Item) })
	}
	if err := specs.Project(ctx, *ticket, view); err != nil {
		return err
	}
	return s.ack(ctx, handle, q, ticket)
}

func closedByHand(snap missions.Snapshot, key string) bool {
	it, ok := snap.Item(key)
	if !ok || !it.Closed {
		return false
	}
	switch it.State {
	case string(mission.StepPassed), string(mission.CheckpointAccepted),
		string(mission.StatusSucceeded), string(mission.StatusCanceled), string(mission.StatusFailed):
		return false
	}
	return true
}

func (s *Sync) ack(ctx context.Context, handle string, q []missions.Outbound, ticket *mission.Ticket) error {
	if len(q) == 0 && ticket != nil {
		return s.Outbox.AckOutbox(ctx, handle, "", ticket)
	}
	for _, o := range q {
		if err := s.Outbox.AckOutbox(ctx, handle, o.Event.ID, ticket); err != nil {
			return err
		}
	}
	return nil
}

func withIdentity(m, from mission.Mission) mission.Mission {
	m.ID, m.Created, m.Schema, m.Repo, m.Slug = from.ID, from.Created, from.Schema, from.Repo, from.Slug
	return m
}

func read(snap missions.Snapshot, from mission.Mission) mission.Mission {
	m := withIdentity(snap.Spec.Mission, from)
	if m.Kind == "" {
		m.Kind = cmp.Or(from.Kind, "implementation")
	}
	if len(m.Steps) == 0 && len(m.Checkpoints) == 0 {
		m.Steps = []mission.Step{specmd.WholeStep()}
	}
	return m
}

func target(r mission.Repo) string {
	if r.Tracker == "github" {
		return "github:" + r.GitHubRepo
	}
	return "linear:" + r.LinearTeam
}

func (s *Sync) Pull(ctx context.Context, since time.Time, full bool) error {
	repos, err := s.Repos.MissionRepos(ctx)
	if err != nil {
		return err
	}
	repos = slices.DeleteFunc(slices.Clone(repos), func(r mission.Repo) bool { return r.Tracker != "github" && r.Tracker != "linear" })
	slices.SortStableFunc(repos, func(a, b mission.Repo) int { return cmp.Compare(b.LinearProject, a.LinearProject) })
	var errs []error
	changes := map[string][]string{}
	for _, repo := range repos {
		at := target(repo)
		specs, err := s.specs(ctx, repo)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", at, err))
			continue
		}
		changed, seen := changes[at]
		if !seen {
			changed, err = specs.Changed(ctx, since)
			changes[at] = changed
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", at, err))
				continue
			}
			errs = append(errs, s.follow(ctx, specs, at, changed, since, full))
		}
		errs = append(errs, s.discover(ctx, specs, repo, changed, full))
	}
	return errors.Join(errs...)
}

func (s *Sync) follow(ctx context.Context, specs missions.Specs, at string, changed []string, since time.Time, full bool) error {
	docs, err := s.Missions.Missions(ctx, missions.Filter{})
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range docs {
		if d.Ticket == nil || !slices.Contains(changed, d.Ticket.ID) && !(full && !missions.Finished(d.Status)) {
			continue
		}
		owner, err := s.Repos.MissionRepo(ctx, d.Repo)
		if err != nil || owner.Tracker != d.Ticket.Tracker || target(owner) != at {
			continue
		}
		if err := s.reconcile(ctx, specs, d.Handle, since); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.Handle, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Sync) discover(ctx context.Context, specs missions.Specs, repo mission.Repo, changed []string, full bool) error {
	docs, err := s.Missions.Missions(ctx, missions.Filter{})
	if err != nil {
		return err
	}
	unknown := func(id string) bool {
		return !slices.ContainsFunc(docs, func(d missions.Doc) bool {
			return d.Ticket != nil && d.Ticket.Tracker == repo.Tracker && d.Ticket.ID == id
		})
	}
	if !full && !slices.ContainsFunc(changed, unknown) {
		return nil
	}
	open, err := specs.Open(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", target(repo), err)
	}
	if docs, err = s.Missions.Missions(ctx, missions.Filter{}); err != nil {
		return err
	}
	var errs []error
	for _, id := range open {
		if unknown(id) && (full || slices.Contains(changed, id)) {
			if err := s.adopt(ctx, specs, repo, id, docs); err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", target(repo), id, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Sync) adopt(ctx context.Context, specs missions.Specs, repo mission.Repo, id string, docs []missions.Doc) error {
	ticket := mission.Ticket{Tracker: repo.Tracker, ID: id, Adopted: true}
	snap, err := specs.Fetch(ctx, ticket, time.Time{})
	if err != nil {
		return err
	}
	top, _ := snap.Item("")
	ticket.URL, ticket.Project = top.URL, snap.Project
	from := snap.Spec.Mission
	if named := handleRE.FindStringSubmatch(from.Goal + "\n" + from.Body); from.Slug == "" && named != nil {
		if from.Repo, from.Slug, err = mission.SplitHandle(named[1]); err != nil {
			return s.refuse(ctx, specs, ticket, err)
		}
	}
	if from.Slug == "" {
		from.Repo, from.Slug = repo.Slug, slugFor(from.Title, snap.Name)
	} else if owner, err := s.Repos.MissionRepo(ctx, from.Repo); err != nil || target(owner) != target(repo) {
		return s.refuse(ctx, specs, ticket, fmt.Errorf("the issue names %s/%s, but %s missions do not live here", from.Repo, from.Slug, from.Repo))
	}
	handle := from.Repo + "/" + from.Slug
	for _, d := range docs {
		if d.Handle == handle && d.Ticket != nil {
			return s.refuse(ctx, specs, ticket, fmt.Errorf("%s already lives at %s", handle, d.Ticket.URL))
		}
		if d.Ticket == nil && d.Repo == from.Repo {
			if r, err := decode(d); err != nil || d.Handle == handle || strings.TrimSpace(r.Mission.Title) == from.Title {
				return err
			}
		}
	}
	from.ID, from.Created, from.Schema = cmp.Or(from.ID, mission.UID("mission-")), cmp.Or(from.Created, mission.Now()), cmp.Or(from.Schema, 1)
	m := read(snap, from)
	block := specmd.Hash(m)
	event := mission.PendingSync{ID: m.ID + "/adopt", Kind: "update"}
	if assignIDs(&m) {
		event.Kind = defineKind
	}
	mission.NormalizeMission(&m)
	ticket.BlockHash, ticket.SpecHash = block, specmd.Hash(m)
	closed := finished(m, snap)
	if err := s.Commands.Adopt(m, ticket, closed, event); err != nil {
		var refused *mission.DomainError
		if errors.As(err, &refused) && refused.Code != "exists" {
			return s.refuse(ctx, specs, ticket, err)
		}
		return err
	}
	s.report(s.Push(ctx, handle))
	return nil
}

func finished(m mission.Mission, snap missions.Snapshot) []string {
	done := func(id string) bool {
		it, ok := snap.Item(id)
		return ok && it.Closed && it.Reason == missions.Completed
	}
	var out []string
	for _, st := range m.Steps {
		if !done(st.ID) {
			return out
		}
		ids := []string{st.ID}
		for _, cp := range m.Checkpoints {
			if cp.After == st.ID {
				if !done(cp.ID) {
					return out
				}
				ids = append(ids, cp.ID)
			}
		}
		out = append(out, ids...)
	}
	return out
}

func (s *Sync) refuse(ctx context.Context, specs missions.Specs, ticket mission.Ticket, cause error) error {
	s.report(fmt.Errorf("%s: %w", ticket.URL, cause))
	note := missions.Note{Key: "unreadable", Body: "This issue can't run as a mission yet: " + cause.Error()}
	return specs.Project(ctx, ticket, missions.View{Notes: []missions.Note{note}})
}

func slugFor(title, name string) string {
	tail := mission.Slugify(name)
	head := mission.Slugify(title)
	if room := 63 - len(tail); len(head) > room {
		head = strings.TrimRight(head[:room], "-")
	}
	if head == "" {
		head = "issue"
	}
	return head + "-" + tail
}

func (s *Sync) reconcile(ctx context.Context, specs missions.Specs, handle string, since time.Time) error {
	d, err := s.Missions.Mission(ctx, handle)
	if err != nil {
		return err
	}
	r, err := decode(d)
	if err != nil || d.Ticket == nil {
		return err
	}
	ticket := *d.Ticket
	snap, err := specs.Fetch(ctx, ticket, since)
	if err != nil {
		return err
	}
	_, readonly := specs.(readOnly)
	finishedNow := r.State.Status.Finished()
	q, err := s.Outbox.Outbox(ctx, handle)
	if err != nil {
		return err
	}
	next, renamed := edited(snap, r.Mission)
	theirs, ours := specmd.Hash(next), specmd.Hash(r.Mission)
	verdict := judge(ticket, r.Mission, next, hasDefine(q))
	switch {
	case finishedNow:
		if err := (desk{specs}).settled(ctx, &ticket, "the mission ended"); err != nil {
			return err
		}
		ticket.BlockHash, ticket.SpecHash = theirs, ours
	case verdict == conflicting:
		if err := (desk{specs}).mark(ctx, &ticket, r.Mission, next); err != nil {
			return err
		}
		next = r.Mission
	case verdict == takeMission:
		if !readonly && !hasDefine(q) {
			if ticket, err = (desk{specs}).publish(ctx, handle, r.Mission, &ticket); err != nil {
				return err
			}
		}
	case verdict == inStep:
		if err := (desk{specs}).settled(ctx, &ticket, matchAgain); err != nil {
			return err
		}
		ticket.BlockHash, ticket.SpecHash = theirs, ours
	default:
		err := s.Commands.Redefine(handle, next, r.State.Revision)
		if moved(err) {
			return err
		}
		if err == nil {
			if err := (desk{specs}).settled(ctx, &ticket, "the mission now runs the tracker's version"); err != nil {
				return err
			}
			ticket.BlockHash, ticket.SpecHash = theirs, theirs
			if renamed {
				if ticket, err = (desk{specs}).publish(ctx, handle, next, &ticket); err != nil {
					return err
				}
			}
			break
		}
		s.report(fmt.Errorf("%s: refused a tracker edit: %w", handle, err))
		if _, perr := specs.Publish(ctx, missions.Spec{Handle: handle, Mission: r.Mission}, &ticket); perr != nil {
			return perr
		}
		note := missions.Note{Item: "", Key: "refused " + strings.TrimPrefix(theirs, "sha256:")[:12],
			Body: "This edit was not applied, so the issue shows the mission as it runs: " + err.Error()}
		if perr := specs.Project(ctx, ticket, missions.View{Notes: []missions.Note{note}}); perr != nil {
			return perr
		}
		restored, perr := specs.Fetch(ctx, ticket, time.Time{})
		if perr != nil {
			return perr
		}
		back, _ := edited(restored, r.Mission)
		ticket.BlockHash, ticket.SpecHash = specmd.Hash(back), ours
	}
	if closed := finished(next, snap); len(closed) > 0 {
		s.report(s.Closer.PassClosed(handle, closed))
	}
	for _, it := range snap.Items {
		if !it.Closed {
			continue
		}
		switch {
		case it.Key == "" && it.Reason == missions.NotPlanned && !r.State.Status.Finished():
			s.report(s.Closer.Cancel(handle, "closed as not planned in "+ticket.Tracker))
		case it.Key == "" && it.Reason == missions.Completed && !r.State.Status.Finished():
			s.report(s.Closer.Complete(handle, "closed as completed in "+ticket.Tracker))
		case strings.HasPrefix(it.Key, "C") && it.Reason == missions.Completed && r.State.Checkpoints[it.Key].Status == mission.CheckpointPending:
			s.report(s.Commands.Decide(handle, it.Key, mission.RulingAccept, "closed in "+ticket.Tracker, s.Owner))
		}
	}
	var keep string
	for _, c := range snap.Comments {
		verb, note := command(c.Body)
		if verb == "" {
			continue
		}
		actor := ""
		if s.Actor != nil {
			actor = s.Actor(ticket.Tracker, c.Author)
		}
		if actor == "" {
			s.report(fmt.Errorf("%s: ignored %s from %s, who maps to no mission actor", handle, verb, c.Author))
			continue
		}
		switch {
		case verb == "/keep" && c.Item == "":
			if ticket.Conflict != nil && c.At.After(parseTime(ticket.Conflict.At)) {
				keep = strings.ToLower(strings.TrimSpace(note))
			}
		case verb == "/cancel" && c.Item == "":
			s.report(s.Closer.Cancel(handle, note))
		case verb == "/accept" && strings.HasPrefix(c.Item, "C"):
			s.report(s.Commands.Decide(handle, c.Item, mission.RulingAccept, note, actor))
		case verb == "/revise" && strings.HasPrefix(c.Item, "C"):
			s.report(s.Commands.Decide(handle, c.Item, mission.RulingRevise, note, actor))
		}
	}
	ticket.Project = snap.Project
	if err := s.Outbox.AckOutbox(ctx, handle, "", &ticket); err != nil {
		return err
	}
	if keep != "" {
		if err := s.Keep(ctx, handle, keep); err != nil {
			s.report(fmt.Errorf("%s: %w", handle, err))
			note := missions.Note{Key: "keep refused", Body: "`/keep " + oneLine(keep) + "` was not applied: " + err.Error()}
			if err := specs.Project(ctx, ticket, missions.View{Notes: []missions.Note{note}}); err != nil {
				return err
			}
		}
	}
	return s.Push(ctx, handle)
}

func edited(snap missions.Snapshot, ours mission.Mission) (next mission.Mission, renamed bool) {
	next = read(snap, ours)
	renamed = assignIDs(&next)
	keepUnchanged(&next, ours)
	mission.NormalizeMission(&next)
	return next, renamed
}

var handleRE = regexp.MustCompile("(?m)^\\**Mission handle:\\**[ \t]*`([^`\n]+)`")

var commandRE = regexp.MustCompile(`^\s*(/accept|/revise|/cancel|/keep)\b[ \t]*(.*)`)

func command(body string) (verb, note string) {
	first, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	m := commandRE.FindStringSubmatch(first)
	if m == nil {
		return "", ""
	}
	return m[1], strings.TrimSpace(m[2])
}

var numbered = regexp.MustCompile(`^[SC](\d+)$`)

func assignIDs(m *mission.Mission) bool {
	next := func(prefix string, ids []string) string {
		top := 0
		for _, id := range ids {
			if n := numbered.FindStringSubmatch(id); n != nil && strings.HasPrefix(id, prefix) {
				v, _ := strconv.Atoi(n[1])
				top = max(top, v)
			}
		}
		return fmt.Sprintf("%s%02d", prefix, top+1)
	}
	renamed := false
	var steps []string
	for _, st := range m.Steps {
		steps = append(steps, st.ID)
	}
	for i := range m.Steps {
		if m.Steps[i].ID == "" {
			m.Steps[i].ID = next("S", steps)
			steps = append(steps, m.Steps[i].ID)
			renamed = true
		}
	}
	var cps []string
	for _, cp := range m.Checkpoints {
		cps = append(cps, cp.ID)
	}
	for i := range m.Checkpoints {
		if m.Checkpoints[i].ID == "" {
			m.Checkpoints[i].ID = next("C", cps)
			cps = append(cps, m.Checkpoints[i].ID)
			renamed = true
		}
	}
	return renamed
}

func sameStep(a, b mission.Step) bool {
	return a.ID == b.ID && strings.TrimSpace(a.Title) == strings.TrimSpace(b.Title) &&
		strings.TrimSpace(a.Instructions) == strings.TrimSpace(b.Instructions) &&
		strings.TrimSpace(a.Acceptance) == strings.TrimSpace(b.Acceptance) &&
		slices.Equal(mission.StepChecks(a), mission.StepChecks(b)) &&
		(a.Needs == nil) == (b.Needs == nil) && slices.Equal(a.Needs, b.Needs) && maps.Equal(a.Labels, b.Labels)
}

func keepUnchanged(next *mission.Mission, ours mission.Mission) {
	for i, st := range next.Steps {
		for _, old := range ours.Steps {
			if sameStep(st, old) {
				next.Steps[i] = old
			}
		}
	}
	for i, cp := range next.Checkpoints {
		for _, old := range ours.Checkpoints {
			if cp.ID == old.ID && cp.After == old.After && strings.TrimSpace(cp.Question) == strings.TrimSpace(old.Question) && (cp.Kind == old.Kind || old.Kind == "") {
				next.Checkpoints[i] = old
			}
		}
	}
	if strings.TrimSpace(next.Body) == strings.TrimSpace(ours.Body) {
		next.Body = ours.Body
	}
	if strings.TrimSpace(next.Goal) == strings.TrimSpace(ours.Goal) {
		next.Goal = ours.Goal
	}
	if maps.Equal(next.Labels, ours.Labels) {
		next.Labels = ours.Labels
	}
}
