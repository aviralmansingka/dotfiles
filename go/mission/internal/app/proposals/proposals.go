package proposals

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions/specmd"
)

const (
	kindLabel    = "mission.edit"
	numberLabel  = "mission.edit.number"
	versionLabel = "mission.edit.version"
	titleLabel   = "mission.edit.title"
	baseLabel    = "mission.edit.base"
	ofLabel      = "mission.edit.of"

	kindThread   = "thread"
	kindAsk      = "ask"
	kindProposal = "proposal"

	Commander = "commander"

	fence = "````"
)

type State string

const (
	Pending  State = "pending"
	Accepted State = "accepted"
	SentBack State = "sent back"
	Replaced State = "replaced"
	Outdated State = "outdated"
)

type Note struct {
	ID       int64
	Author   string
	At       time.Time
	Text     string
	Edit     *Edit
	Decision *Decision
}

type Edit struct {
	Number  int
	Version int
	Title   string
	State   State
	Hunks   []Hunk

	base string
}

type Decision struct {
	Accepted bool
	Number   int
	Version  int
}

type Draft struct {
	Brief  []byte
	Title  string
	Note   string
	Edit   int
	Author string
}

type Receipt struct {
	Handle  string `json:"handle"`
	Edit    int    `json:"edit"`
	Version int    `json:"version"`
	Thread  int64  `json:"thread"`
	Message int64  `json:"message"`
	Diff    string `json:"diff"`
}

type Proposals struct {
	Definer *define.Definer
	Bus     func() (bus.Store, error)
}

type attachments interface {
	Attachment(ctx context.Context, ref string) (bus.Attachment, string, error)
}

func (p *Proposals) Threads(ctx context.Context) (map[string][]Note, error) {
	b, err := p.Bus()
	if err != nil {
		return nil, err
	}
	roots, err := b.Read(ctx, bus.ReadFilter{Prefix: "m/", Labels: map[string]string{kindLabel: kindThread}})
	if err != nil {
		return nil, ledger.BusError(err)
	}
	out := map[string][]Note{}
	for _, root := range roots {
		thread, err := b.Read(ctx, bus.ReadFilter{Thread: root.ID})
		if err != nil {
			return nil, ledger.BusError(err)
		}
		out[strings.TrimPrefix(root.Channel, "m/")] = notes(thread)
	}
	return out, nil
}

func Aged(notes []Note, r mission.Record) []Note {
	out := slices.Clone(notes)
	for i, n := range out {
		if n.Edit != nil && n.Edit.State == Pending && (n.Edit.base != r.State.SpecHash || r.State.Status.Finished()) {
			old := *n.Edit
			old.State = Outdated
			out[i].Edit = &old
		}
	}
	return out
}

func notes(thread []bus.Message) []Note {
	var out []Note
	latest := map[int]*Edit{}
	for _, m := range thread {
		if m.Re == 0 || m.DeletedAt != nil {
			continue
		}
		n := Note{ID: m.ID, Author: m.Author, At: m.CreatedAt, Text: m.Text}
		number, _ := strconv.Atoi(m.Labels[numberLabel])
		version, _ := strconv.Atoi(m.Labels[versionLabel])
		switch kind := m.Labels[kindLabel]; kind {
		case kindAsk:
			n.Text = strings.TrimPrefix(m.Text, "@"+Commander+" ")
		case kindProposal:
			note, diff := split(m.Text)
			n.Text = note
			n.Edit = &Edit{Number: number, Version: version, Title: m.Labels[titleLabel], State: Pending, Hunks: hunksIn(diff), base: m.Labels[baseLabel]}
			if old := latest[number]; old != nil && old.State == Pending {
				old.State = Replaced
			}
			latest[number] = n.Edit
		case string(Accepted), string(SentBack):
			n.Text = said(m.Text)
			n.Decision = &Decision{Accepted: kind == string(Accepted), Number: number, Version: version}
			for _, o := range out {
				if strconv.FormatInt(o.ID, 10) == m.Labels[ofLabel] && o.Edit != nil {
					o.Edit.State = State(kind)
				}
			}
		}
		out = append(out, n)
	}
	return out
}

func (p *Proposals) Propose(ctx context.Context, h string, d Draft) (Receipt, error) {
	var zero Receipt
	d.Title, d.Note = strings.Join(strings.Fields(d.Title), " "), strings.TrimSpace(d.Note)
	if d.Title == "" || d.Note == "" {
		return zero, mission.Problem("usage", "propose needs a --title for the edit and a --note that says why")
	}
	next, err := p.Definer.Read(h, d.Brief)
	if err != nil {
		return zero, err
	}
	before, after, brief, err := p.Definer.Preview(h, next)
	if err != nil {
		return zero, err
	}
	if specmd.Hash(before.Mission) == specmd.Hash(after.Mission) {
		return zero, mission.Problem("no_change", "the brief matches the current spec of %s", h)
	}
	b, err := p.Bus()
	if err != nil {
		return zero, err
	}
	root, thread, err := p.open(ctx, b, before)
	if err != nil {
		return zero, err
	}
	number, version, err := following(notes(thread), d.Edit)
	if err != nil {
		return zero, err
	}
	general, err := ledger.Actor("")
	if err != nil {
		return zero, err
	}
	if err := b.RegisterActor(ctx, general, ""); err != nil {
		return zero, ledger.BusError(err)
	}
	diff := render(hunks(before.Mission, after.Mission))
	id, err := ledger.PostOnce(ctx, b, bus.PostInput{Channel: root.Channel, Re: root.ID, Author: d.Author, Reserved: true, Mentions: []string{general},
		Text: name(number, version) + " · " + d.Title + "\n\n" + d.Note + "\n\n" + fence + "diff\n" + diff + "\n" + fence,
		Labels: map[string]string{"kind": "edit", kindLabel: kindProposal, numberLabel: strconv.Itoa(number), versionLabel: strconv.Itoa(version),
			titleLabel: d.Title, baseLabel: before.State.SpecHash},
		IdempotencyKey: fmt.Sprintf("edit/%s/%d/%d", before.Mission.ID, number, version),
		Attachments:    []bus.AttachmentInput{{Name: "brief.md", ContentType: "text/markdown", Data: brief}}})
	if err != nil {
		return zero, ledger.BusError(err)
	}
	return Receipt{Handle: h, Edit: number, Version: version, Thread: root.ID, Message: id, Diff: diff}, nil
}

func following(all []Note, revise int) (number, version int, err error) {
	for _, n := range all {
		if n.Edit == nil {
			continue
		}
		if revise == 0 {
			number = max(number, n.Edit.Number)
		}
		if n.Edit.Number == revise {
			number, version = revise, max(version, n.Edit.Version)
			if n.Edit.State == Accepted {
				return 0, 0, mission.Problem("edit_accepted", "edit #%d is already accepted; propose a new edit without --edit", revise)
			}
		}
	}
	if revise == 0 {
		return number + 1, 1, nil
	}
	if number == 0 {
		return 0, 0, mission.Problem("not_found", "there is no edit #%d to revise", revise)
	}
	return number, version + 1, nil
}

func (p *Proposals) Ask(ctx context.Context, h, text, actor string) error {
	if text = strings.TrimSpace(text); text == "" {
		return mission.Problem("usage", "say what to change")
	}
	r, err := p.Definer.Ledger.Load(h)
	if err != nil {
		return err
	}
	if err := r.RequireOpen(); err != nil {
		return err
	}
	b, err := p.Bus()
	if err != nil {
		return err
	}
	root, _, err := p.open(ctx, b, r)
	if err != nil {
		return err
	}
	return p.tell(ctx, b, bus.PostInput{Channel: root.Channel, Re: root.ID, Author: actor, Text: "@" + Commander + " " + text,
		Labels: map[string]string{kindLabel: kindAsk}})
}

func (p *Proposals) tell(ctx context.Context, b bus.Store, in bus.PostInput) error {
	cody, err := ledger.Actor(Commander)
	if err != nil {
		return err
	}
	if err := b.RegisterActor(ctx, cody, ""); err != nil {
		return ledger.BusError(err)
	}
	in.Mentions, in.Reserved = []string{cody}, true
	_, err = ledger.PostOnce(ctx, b, in)
	if err != nil {
		return ledger.BusError(err)
	}
	return nil
}

func (p *Proposals) Accept(ctx context.Context, h string, id int64, actor string) error {
	b, m, e, err := p.pending(ctx, h, id, actor)
	if err != nil {
		return err
	}
	r, err := p.Definer.Ledger.Load(h)
	if err != nil {
		return err
	}
	if r.State.SpecHash != e.base {
		return mission.Problem("edit_outdated", "the spec changed after %s was written; send it back so Cody rebases it", name(e.Number, e.Version))
	}
	files, ok := b.(attachments)
	if !ok || len(m.Attachments) == 0 {
		return mission.Problem("not_found", "%s has no brief to apply", name(e.Number, e.Version))
	}
	_, path, err := files.Attachment(ctx, strconv.FormatInt(m.Attachments[0].ID, 10))
	if err != nil {
		return ledger.BusError(err)
	}
	brief, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	next, err := p.Definer.Read(h, brief)
	if err != nil {
		return err
	}
	revision := ""
	if r.State.Revision > 0 {
		revision = strconv.Itoa(r.State.Revision)
	}
	if _, err := p.Definer.Define(h, next, revision); err != nil {
		return err
	}
	_, err = ledger.PostOnce(ctx, b, decision(m, e, Accepted, actor, "The spec of "+h+" now has this change."))
	if err != nil {
		return ledger.BusError(err)
	}
	return nil
}

func (p *Proposals) SendBack(ctx context.Context, h string, id int64, feedback, actor string) error {
	if feedback = strings.TrimSpace(feedback); feedback == "" {
		return mission.Problem("usage", "say what to change")
	}
	b, m, e, err := p.pending(ctx, h, id, actor)
	if err != nil {
		return err
	}
	in := decision(m, e, SentBack, actor, feedback)
	in.Text = "@" + Commander + " " + in.Text + fmt.Sprintf("\n\nRevise it with `mission --as commander propose %s --edit %d --file brief.md --title TITLE --note WHY`.", h, e.Number)
	return p.tell(ctx, b, in)
}

func (p *Proposals) pending(ctx context.Context, h string, id int64, actor string) (bus.Store, bus.Message, *Edit, error) {
	var none bus.Message
	_, profile, _ := strings.Cut(actor, "/")
	if err := mission.Allow(profile, "accept"); err != nil {
		return nil, none, nil, err
	}
	b, err := p.Bus()
	if err != nil {
		return nil, none, nil, err
	}
	thread, err := b.Read(ctx, bus.ReadFilter{Channel: "m/" + h, Thread: id})
	if err != nil {
		return nil, none, nil, ledger.BusError(err)
	}
	for _, n := range notes(thread) {
		if n.ID != id || n.Edit == nil {
			continue
		}
		if n.Edit.State != Pending {
			return nil, none, nil, mission.Problem("edit_decided", "%s is already %s", name(n.Edit.Number, n.Edit.Version), n.Edit.State)
		}
		i := slices.IndexFunc(thread, func(m bus.Message) bool { return m.ID == id })
		return b, thread[i], n.Edit, nil
	}
	return nil, none, nil, mission.Problem("not_found", "message %d in %s is not a spec edit", id, h)
}

func decision(m bus.Message, e *Edit, s State, actor, text string) bus.PostInput {
	return bus.PostInput{Channel: m.Channel, Re: m.Re, ReplyTo: m.ID, Author: actor, Reserved: true,
		Text: name(e.Number, e.Version) + " " + string(s) + "\n\n" + text,
		Labels: map[string]string{"kind": "decision", kindLabel: string(s), numberLabel: strconv.Itoa(e.Number), versionLabel: strconv.Itoa(e.Version),
			ofLabel: strconv.FormatInt(m.ID, 10)},
		IdempotencyKey: fmt.Sprintf("edit/%d/decision", m.ID)}
}

func (p *Proposals) open(ctx context.Context, b bus.Store, r mission.Record) (bus.Message, []bus.Message, error) {
	var none bus.Message
	author, err := ledger.Actor(Commander)
	if err != nil {
		return none, nil, err
	}
	id, err := ledger.PostOnce(ctx, b, bus.PostInput{Channel: "m/" + r.Handle, Author: author, Reserved: true,
		Text: r.Handle + ": spec edits\n\nCody proposes changes to this mission's spec here. Nothing changes until the general accepts one on the Missions page.\n\n" +
			"Cody: write the current brief with `mission --as commander propose " + r.Handle + " --output brief.md`, edit it, then run " +
			"`mission --as commander propose " + r.Handle + " --file brief.md --title TITLE --note WHY`. Do not run `mission define` for a change asked for here.",
		IdempotencyKey: "thread/" + r.Mission.ID + "/edits", Labels: map[string]string{"kind": "thread", kindLabel: kindThread}})
	if err != nil {
		return none, nil, ledger.BusError(err)
	}
	thread, err := b.Read(ctx, bus.ReadFilter{Thread: id})
	if err != nil {
		return none, nil, ledger.BusError(err)
	}
	if len(thread) == 0 {
		return none, nil, ledger.BusError(errors.Join(bus.ErrNotFound, fmt.Errorf("edit thread %d", id)))
	}
	return thread[0], thread, nil
}

func name(number, version int) string { return fmt.Sprintf("edit #%d v%d", number, version) }

func said(text string) string {
	parts := strings.SplitN(text, "\n\n", 2)
	body := parts[len(parts)-1]
	if at := strings.LastIndex(body, "\n\nRevise it with `mission"); at >= 0 {
		body = body[:at]
	}
	return body
}

func split(text string) (note, diff string) {
	_, body, _ := strings.Cut(text, "\n\n")
	note, diff, _ = strings.Cut(body, "\n\n"+fence+"diff\n")
	return note, strings.TrimSuffix(diff, "\n"+fence)
}

type Hunk struct {
	Part  string
	Lines []string
}

func hunks(before, after mission.Mission) []Hunk {
	var out []Hunk
	for _, c := range specmd.Diff(before, after) {
		part := c.Part
		if strings.HasPrefix(part, "S") {
			title, _, _ := strings.Cut(cmp.Or(c.Tracker, c.Mission), "\n")
			part += " · " + title
		}
		out = append(out, Hunk{Part: part, Lines: lineDiff(c.Mission, c.Tracker)})
	}
	return out
}

func lineDiff(before, after string) []string {
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return slices.DeleteFunc(strings.Split(s, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
	}
	a, b := lines(before), lines(after)
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var all []string
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			all, i, j = append(all, "  "+a[i]), i+1, j+1
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			all, i = append(all, "- "+a[i]), i+1
		default:
			all, j = append(all, "+ "+b[j]), j+1
		}
	}
	changed := func(i int) bool { return i >= 0 && i < len(all) && all[i][0] != ' ' }
	var out []string
	for i, l := range all {
		if changed(i-1) || changed(i) || changed(i+1) {
			out = append(out, l)
		}
	}
	return out
}

func render(hs []Hunk) string {
	var out []string
	for _, h := range hs {
		out = append(append(out, "@@ "+h.Part), h.Lines...)
	}
	return strings.Join(out, "\n")
}

func hunksIn(diff string) []Hunk {
	var out []Hunk
	for _, l := range strings.Split(diff, "\n") {
		if part, ok := strings.CutPrefix(l, "@@ "); ok {
			out = append(out, Hunk{Part: part})
		} else if len(out) > 0 {
			out[len(out)-1].Lines = append(out[len(out)-1].Lines, l)
		}
	}
	return out
}
