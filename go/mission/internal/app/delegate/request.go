package delegate

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type DefineInput struct {
	Handle   string
	Mission  mission.Mission
	Revision string
	Sender   string
	Sources  []int64
}

type RequestDefiner struct {
	Ledger  *ledger.Ledger
	Store   bus.Store
	Definer *define.Definer
}

func (d *RequestDefiner) Define(ctx context.Context, in DefineInput) (any, error) {
	r, err := d.Ledger.Load(in.Handle)
	var problem *mission.DomainError
	found := err == nil
	if !found && !(errors.As(err, &problem) && problem.Code == "not_found") {
		return nil, err
	}
	if found && !slices.ContainsFunc(in.Sources, r.State.AskedIn) {
		return nil, mission.Problem("other_request", "%s was not defined from message #%d; define it without --source, and the general starts it by name", in.Handle, in.Sources[0])
	}
	requests := slices.Clone(r.State.Requests)
	requests = append(requests, in.Sources...)
	slices.Sort(requests)
	requests = slices.Compact(requests)
	if _, err := readRequest(ctx, d.Store, requests, in.Sender); err != nil {
		return nil, err
	}
	record := func(st *mission.State) { st.Requests = requests }
	out, err := d.Definer.Define(in.Handle, in.Mission, in.Revision, record)
	if err != nil || !found || slices.Equal(requests, r.State.Requests) {
		return out, err
	}
	r, err = d.Ledger.Update(in.Handle, func(r *mission.Record) error {
		record(&r.State)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ledger.View(r), nil
}

func ReadMessage(ctx context.Context, store bus.Store, id int64) (bus.Message, error) {
	got, err := store.Read(ctx, bus.ReadFilter{After: id - 1, Before: id + 1, Limit: 1})
	if err != nil {
		return bus.Message{}, err
	}
	if len(got) == 0 {
		return bus.Message{}, mission.Problem("not_found", "message #%d does not exist", id)
	}
	return got[0], nil
}

func readRequest(ctx context.Context, store bus.Store, ids []int64, sender string) ([]bus.Message, error) {
	var out []bus.Message
	for i, id := range ids {
		m, err := ReadMessage(ctx, store, id)
		if err != nil {
			return nil, err
		}
		source := m
		if i > 0 {
			source.Re = 0
		}
		if err := checkStartSource(source, sender); err != nil {
			return nil, err
		}
		if strings.TrimSpace(OwnWords(m.Text)) == "" {
			return nil, mission.Problem("forbidden", "message #%d only quotes other text", id)
		}
		if i > 0 {
			answered, err := answers(ctx, store, out[i-1], m, sender)
			if err != nil {
				return nil, err
			}
			if !answered {
				return nil, mission.Problem("not_an_answer", "message #%d does not answer a question you asked about request #%d", id, out[i-1].ID)
			}
		}
		out = append(out, m)
	}
	return out, nil
}

func answers(ctx context.Context, store bus.Store, ask, answer bus.Message, sender string) (bool, error) {
	if answer.Channel != ask.Channel {
		return false, nil
	}
	inThread := func(m bus.Message) bool { return m.Re != 0 && (m.Re == ask.ID || m.Re == ask.Re) }
	after := ask.ID
	asked, interrupted := false, false
	for {
		got, err := store.Read(ctx, bus.ReadFilter{Channel: ask.Channel, After: after, Before: answer.ID, Limit: 200})
		if err != nil || len(got) == 0 {
			return asked && (answer.Re == 0 || inThread(answer)), err
		}
		for _, m := range got {
			after = m.ID
			switch {
			case m.DeletedAt != nil || m.Labels["kind"] == "report" || m.Re != 0 && !inThread(m):
			case m.Author == ask.Author:
				asked = asked && m.Re == 0 && inThread(answer)
				interrupted = interrupted || m.Re == 0
			case m.Author == sender && strings.Contains(OwnWords(m.Text), "?"):
				about := m.Re != 0 || !interrupted || namesMessage(m.Text, ask.ID)
				if about && m.ID == answer.Re {
					return true, nil
				}
				asked = asked || about
			}
		}
	}
}

func namesMessage(text string, id int64) bool {
	return regexp.MustCompile(`#` + strconv.FormatInt(id, 10) + `\b`).MatchString(text)
}

var fencedText = regexp.MustCompile("(?s)```.*?(?:```|$)")

func OwnWords(text string) string {
	lines := strings.Split(fencedText.ReplaceAllString(text, ""), "\n")
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), ">") }), "\n")
}

var (
	clause       = `(?:^|[.!?,;:()\n–—-]\s*|\b(?:and|but|please|just|so|then|yet)\s+)`
	theWork      = `(?:\s*(?:$|[.!?,;:)\n])|\s+(?:it|this|that|them|these|those|any(?:thing)?|either|both|yet|now|until|before|on|work(?:ing)?|the work|(?:\S+ )?missions?|[a-z0-9-]+/[a-z0-9-]+)\b)`
	negatedStart = regexp.MustCompile(clause + `(?:(?:do not|don['’]?t|never)\s+(?:(?:ever|yet|actually|even|you|just|automatically)\s+)*(?:start|launch|run|begin|kick off)` + theWork + `|hold off\b|not yet\b)|\b(?:not to (?:start|launch|run)|without (?:starting|launching|running))` + theWork)
	defineOnly   = regexp.MustCompile(clause + `(?:just |only )?(?:file|draft|define|plan)\s+(?:it|this|that|them|these|those|only|(?:a |an |the |two |three )?(?:missions?|issues?|tickets?))\b`)
	startNow     = regexp.MustCompile(clause + `(?:start|launch|run|kick off|begin)\s+(?:it|this|that|them|these|those|both|all|now|everything|right away)\b`)
)

func holdsStart(request []bus.Message) (int64, bool) {
	for _, m := range slices.Backward(request) {
		text := strings.ToLower(OwnWords(m.Text))
		switch {
		case negatedStart.MatchString(text):
			return m.ID, true
		case startNow.MatchString(text):
			return 0, false
		case defineOnly.MatchString(text):
			return m.ID, true
		}
	}
	return 0, false
}
