package delegate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type StartInput struct {
	Sender  string `json:"sender"`
	Source  int64  `json:"source"`
	Mission string `json:"mission,omitempty"`
}

type StartOutcome struct {
	Mission    string        `json:"mission,omitempty"`
	Source     int64         `json:"source"`
	Host       string        `json:"host,omitempty"`
	Outcome    string        `json:"outcome,omitempty"`
	Code       string        `json:"code,omitempty"`
	Captain    string        `json:"captain,omitempty"`
	Sortie     int           `json:"sortie,omitempty"`
	Session    string        `json:"session,omitempty"`
	Seat       *mission.Seat `json:"seat,omitempty"`
	Duplicate  bool          `json:"duplicate"`
	Report     int64         `json:"report,omitempty"`
	Blocker    string        `json:"blocker,omitempty"`
	Candidates []string      `json:"candidates,omitempty"`
	Question   int64         `json:"question,omitempty"`
}

type CommanderStarter struct {
	Ledger  *ledger.Ledger
	Store   bus.Store
	Sorties *sortie.Sorties
}

func (s *CommanderStarter) Start(ctx context.Context, in StartInput) (StartOutcome, error) {
	if in.Source <= 0 {
		return StartOutcome{}, mission.Problem("usage", "a delegated start needs the general's request: --source MESSAGE")
	}
	if err := mission.Allow(bus.DelegationProfile(in.Sender), "start_delegated"); err != nil {
		return StartOutcome{}, err
	}
	source, err := ReadMessage(ctx, s.Store, in.Source)
	if err != nil {
		return StartOutcome{}, err
	}
	records, err := s.Ledger.Records.List()
	if err != nil {
		return StartOutcome{}, err
	}
	if ref := strings.TrimSpace(in.Mission); ref != "" {
		if target, err := resolveStartRef(records, ref); err == nil && target.State.AskedIn(source.ID) {
			return s.startAsked(ctx, in, target)
		}
	}
	if err := checkStartSource(source, in.Sender); err != nil {
		return StartOutcome{}, err
	}
	return s.startNamed(ctx, in, source, records)
}

func (s *CommanderStarter) startAsked(ctx context.Context, in StartInput, target mission.Record) (StartOutcome, error) {
	request, err := readRequest(ctx, s.Store, target.State.Requests, in.Sender)
	if err != nil {
		return StartOutcome{}, err
	}
	if id, held := holdsStart(request); held {
		return StartOutcome{}, mission.Problem("start_declined", "message #%d says not to start %s; leave it ready", id, target.Handle)
	}
	return s.withLock(target.Handle, func() (StartOutcome, error) {
		if out, ok, err := s.started(ctx, target.Handle, target.State.Requests); err != nil || ok {
			out.Duplicate = ok
			return out, err
		}
		out, err := s.launch(ctx, in, target.Handle, target.State.Requests)
		if err == nil && out.Outcome == "blocked" {
			err = mission.Problem(out.Code, "%s", out.Blocker)
		}
		return out, err
	})
}

func (s *CommanderStarter) startNamed(ctx context.Context, in StartInput, source bus.Message, records []mission.Record) (StartOutcome, error) {
	if msg, ok, err := s.reported(ctx, in.Source); err != nil {
		return StartOutcome{}, err
	} else if ok {
		return outcomeFromReport(msg, true)
	}
	ask, ok := parseStartRequest(source.Text)
	if !ok || ask.Ref == "" {
		return StartOutcome{}, mission.Problem("not_a_start_request", "message #%d is not an explicit start request for a mission, and the mission was not defined from it", source.ID)
	}
	chosen, err := resolveStartRef(records, ask.Ref)
	var ambiguous *AmbiguousError
	if errors.As(err, &ambiguous) {
		return s.clarify(ctx, in.Source, in.Sender, ambiguous)
	}
	if err != nil {
		return StartOutcome{}, err
	}
	if ref := strings.TrimSpace(in.Mission); ref != "" {
		target, err := resolveStartRef(records, ref)
		if errors.As(err, &ambiguous) {
			return s.clarify(ctx, in.Source, in.Sender, ambiguous)
		}
		if err != nil {
			return StartOutcome{}, err
		}
		if target.Handle != chosen.Handle {
			return StartOutcome{}, mission.Problem("mismatch", "request #%d asks to start %s, not %s", source.ID, chosen.Handle, target.Handle)
		}
	}
	return s.withLock(chosen.Handle, func() (StartOutcome, error) {
		if msg, ok, err := s.reported(ctx, in.Source); err != nil {
			return StartOutcome{}, err
		} else if ok {
			return outcomeFromReport(msg, true)
		}
		out, ok, err := s.started(ctx, chosen.Handle, []int64{in.Source})
		if err != nil {
			return StartOutcome{}, err
		}
		if !ok {
			if out, err = s.launch(ctx, in, chosen.Handle, []int64{in.Source}); err != nil {
				return StartOutcome{}, err
			}
		}
		if out.Outcome == "blocked" {
			return s.blocked(ctx, in.Sender, out)
		}
		return s.report(ctx, in.Sender, out)
	})
}

func (s *CommanderStarter) launch(ctx context.Context, in StartInput, handle string, request []int64) (StartOutcome, error) {
	r, err := s.Ledger.Load(handle)
	if err != nil {
		return StartOutcome{}, err
	}
	host := s.Sorties.Host.Machine()
	if h, err := s.Sorties.Worktree.Home(r); err == nil && h != "" {
		host = h
	}
	out := StartOutcome{Mission: handle, Source: in.Source, Host: host, Outcome: "blocked"}
	if r.State.Status != mission.StatusReady {
		out.Code, out.Blocker = "not_ready", fmt.Sprintf("%s is %s, not ready; only a ready mission can start", handle, r.State.Status)
		return out, nil
	}
	view, err := s.Sorties.StartOnRequest(handle, bus.DelegationProfile(in.Sender), in.Source)
	if err != nil {
		out.Code, out.Blocker = "start_failed", err.Error()
		var d *mission.DomainError
		if errors.As(err, &d) {
			out.Code, out.Blocker = d.Code, d.Message
		}
		if out.Code == "invalid_move" {
			if won, ok, err := s.waitStarted(ctx, handle, request); err == nil && ok {
				won.Duplicate = true
				return won, nil
			}
		}
		return out, nil
	}
	out.Outcome, out.Captain, out.Sortie, out.Session, out.Seat = "started", view.Captain, view.Sortie, view.SessionFile, view.Seat
	return out, nil
}

func (s *CommanderStarter) withLock(handle string, fn func() (StartOutcome, error)) (StartOutcome, error) {
	root := ""
	if s.Sorties.Files != nil {
		root = s.Sorties.Files.Root()
	}
	if root == "" {
		return fn()
	}
	dir := filepath.Join(root, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return StartOutcome{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "start-"+strings.ReplaceAll(handle, "/", "_")+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return StartOutcome{}, err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return StartOutcome{}, err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

func checkStartSource(m bus.Message, sender string) error {
	if m.ID == 0 || m.DeletedAt != nil {
		return mission.Problem("forbidden", "request #%d is missing or deleted", m.ID)
	}
	commander, ok := bus.ConversationWith(m.Channel, m.Re, m.Author)
	if !ok {
		return mission.Problem("forbidden", "message #%d is not a person's top-level request in a commander's chat", m.ID)
	}
	if sender != commander {
		return mission.Problem("forbidden", "only %s may start message #%d for the general", commander, m.ID)
	}
	return nil
}

func (s *CommanderStarter) clarify(ctx context.Context, source int64, sender string, ambiguous *AmbiguousError) (StartOutcome, error) {
	text := fmt.Sprintf("Which mission should I start for request #%d: %s? Nothing was started.", source, strings.Join(ambiguous.candidates, ", "))
	request, err := ReadMessage(ctx, s.Store, source)
	if err != nil {
		return StartOutcome{}, err
	}
	chat := request.Channel
	p, err := s.Store.Post(ctx, bus.PostInput{
		Channel:        chat,
		Author:         sender,
		Text:           text,
		Labels:         map[string]string{"kind": "commander-start-clarify", "start.source": strconv.FormatInt(source, 10)},
		Reserved:       true,
		IdempotencyKey: "start/" + strconv.FormatInt(source, 10) + "/clarify",
	})
	if err != nil {
		return StartOutcome{}, ledger.BusError(err)
	}
	out := StartOutcome{Source: source, Outcome: "clarify", Candidates: ambiguous.candidates, Question: p.Message.ID}
	return out, mission.Problem("ambiguous_target", "%v for request #%d; asked in %s and started nothing", ambiguous, source, chat)
}

func (s *CommanderStarter) reported(ctx context.Context, source int64) (bus.Message, bool, error) {
	request, err := ReadMessage(ctx, s.Store, source)
	if err != nil {
		return bus.Message{}, false, err
	}
	msgs, err := s.Store.Read(ctx, bus.ReadFilter{Channel: request.Channel, Labels: map[string]string{"kind": "commander-start", "start.source": strconv.FormatInt(source, 10)}, Limit: 10})
	if err != nil {
		return bus.Message{}, false, err
	}
	if len(msgs) == 0 {
		return bus.Message{}, false, nil
	}
	return msgs[len(msgs)-1], true, nil
}

func (s *CommanderStarter) started(ctx context.Context, handle string, request []int64) (StartOutcome, bool, error) {
	r, err := s.Ledger.Load(handle)
	if err != nil {
		return StartOutcome{}, false, err
	}
	for _, so := range r.State.Sorties {
		if slices.Contains(request, so.Request) && so.Captain != "" {
			host := cmp.Or(so.Machine, s.Sorties.Host.Machine())
			return StartOutcome{Mission: handle, Source: so.Request, Host: host, Outcome: "started", Captain: so.Captain, Sortie: so.Number, Session: so.Session, Seat: so.Seat}, true, nil
		}
	}
	return StartOutcome{}, false, nil
}

func (s *CommanderStarter) waitStarted(ctx context.Context, handle string, request []int64) (StartOutcome, bool, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		if out, ok, err := s.started(ctx, handle, request); err != nil {
			return StartOutcome{}, false, err
		} else if ok {
			return out, true, nil
		}
		if time.Now().After(deadline) {
			return StartOutcome{}, false, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (s *CommanderStarter) report(ctx context.Context, sender string, out StartOutcome) (StartOutcome, error) {
	request, err := ReadMessage(ctx, s.Store, out.Source)
	if err != nil {
		return out, err
	}
	labels := startLabels(out)
	p, err := s.Store.Post(ctx, bus.PostInput{
		Channel:        request.Channel,
		Author:         sender,
		Text:           startReportText(out),
		Labels:         labels,
		Reserved:       true,
		IdempotencyKey: "start/" + strconv.FormatInt(out.Source, 10) + "/outcome",
	})
	if err != nil {
		return out, ledger.BusError(err)
	}
	out.Report = p.Message.ID
	if out.Duplicate || p.Duplicate {
		out.Duplicate = true
	}
	return out, nil
}

func (s *CommanderStarter) blocked(ctx context.Context, sender string, out StartOutcome) (StartOutcome, error) {
	reported, err := s.report(ctx, sender, out)
	if err != nil {
		return reported, err
	}
	return reported, mission.Problem(out.Code, "%s", out.Blocker)
}

func startLabels(out StartOutcome) map[string]string {
	labels := map[string]string{
		"kind":          "commander-start",
		"start.source":  strconv.FormatInt(out.Source, 10),
		"start.mission": out.Mission,
		"start.host":    out.Host,
		"start.outcome": out.Outcome,
	}
	if out.Code != "" {
		labels["start.code"] = out.Code
	}
	if out.Captain != "" {
		labels["start.captain"] = out.Captain
	}
	if out.Sortie > 0 {
		labels["start.sortie"] = strconv.Itoa(out.Sortie)
	}
	if out.Session != "" {
		labels["start.session"] = out.Session
	}
	if out.Blocker != "" {
		labels["start.blocker"] = singleLine(out.Blocker)
	}
	return labels
}

func startReportText(out StartOutcome) string {
	host := cmp.Or(out.Host, "unknown")
	switch out.Outcome {
	case "started":
		text := fmt.Sprintf("Started %s for request #%d on %s: captain %s, sortie %d", out.Mission, out.Source, host, out.Captain, out.Sortie)
		if out.Session != "" {
			text += ", session " + out.Session
		}
		return text + "."
	default:
		return fmt.Sprintf("Could not start %s for request #%d on %s: %s.", out.Mission, out.Source, host, strings.TrimRight(singleLine(out.Blocker), "."))
	}
}

func outcomeFromReport(msg bus.Message, duplicate bool) (StartOutcome, error) {
	out := StartOutcome{
		Mission:   msg.Labels["start.mission"],
		Source:    parseInt64(msg.Labels["start.source"]),
		Host:      msg.Labels["start.host"],
		Outcome:   msg.Labels["start.outcome"],
		Code:      msg.Labels["start.code"],
		Captain:   msg.Labels["start.captain"],
		Sortie:    int(parseInt64(msg.Labels["start.sortie"])),
		Session:   msg.Labels["start.session"],
		Duplicate: duplicate,
		Report:    msg.ID,
		Blocker:   msg.Labels["start.blocker"],
	}
	if out.Outcome == "blocked" {
		return out, mission.Problem(cmp.Or(out.Code, "start_failed"), "%s", out.Blocker)
	}
	return out, nil
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func singleLine(s string) string { return strings.Join(strings.Fields(s), " ") }

type startAsk struct {
	Text string
	Ref  string
}

var (
	urlRef      = regexp.MustCompile(`https?://[^\s]+`)
	handleRef   = regexp.MustCompile(`(?:^|[\s("'])([A-Za-z0-9-]+/[A-Za-z0-9-]+)`)
	ticketRef   = regexp.MustCompile(`\b[A-Z][A-Z0-9]{0,10}-[0-9]{1,7}\b`)
	theMission  = regexp.MustCompile(`\bthe\s+([a-z0-9][a-z0-9-]*)\s+mission\b`)
	namedMiss   = regexp.MustCompile(`\bmission\s+(?:named\s+|called\s+)?([a-z0-9][a-z0-9-]*)\b`)
	hostClause  = regexp.MustCompile(`\s+on\s+.*$`)
	startTokens = map[string]bool{"it": true, "this": true, "that": true, "them": true, "mission": true, "the": true, "a": true, "an": true, "on": true, "in": true, "at": true, "for": true, "to": true, "up": true, "now": true, "please": true, "and": true, "or": true, "of": true, "with": true, "from": true, "ready": true, "new": true, "named": true, "called": true}
)

func parseStartRequest(text string) (startAsk, bool) {
	for _, sentence := range splitSentences(text) {
		rem, ok := startRemainder(sentence)
		if !ok {
			continue
		}
		return startAsk{Text: sentence, Ref: extractStartRef(rem)}, true
	}
	return startAsk{}, false
}

func splitSentences(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		start := 0
		for i := 0; i < len(line); i++ {
			c := line[i]
			if c == '?' || c == '!' || c == '.' && (i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t') {
				if s := strings.TrimSpace(line[start : i+1]); s != "" {
					out = append(out, s)
				}
				start = i + 1
			}
		}
		if s := strings.TrimSpace(line[start:]); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func startRemainder(sentence string) (string, bool) {
	s := strings.TrimSpace(sentence)
	for {
		changed := false
		low := strings.ToLower(s)
		for _, prefix := range []string{"@commander", "@cody", "commander", "cody"} {
			if low == prefix {
				return "", false
			}
			if strings.HasPrefix(low, prefix) && (len(low) == len(prefix) || strings.ContainsAny(low[len(prefix):len(prefix)+1], " ,:")) {
				s = strings.TrimSpace(strings.TrimLeft(s[len(prefix):], " ,:"))
				changed = true
				break
			}
		}
		if changed {
			continue
		}
		low = strings.ToLower(s)
		for _, prefix := range []string{"please", "pls", "kindly", "can you", "could you", "would you", "will you", "go ahead and", "let's", "lets"} {
			if low == prefix {
				return "", false
			}
			if strings.HasPrefix(low, prefix) && (len(low) == len(prefix) || strings.ContainsAny(low[len(prefix):len(prefix)+1], " ,")) {
				s = strings.TrimSpace(strings.TrimLeft(s[len(prefix):], " ,"))
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	low := strings.ToLower(s)
	i := strings.IndexAny(low, " \t,")
	word, rest := low, ""
	if i >= 0 {
		word, rest = low[:i], strings.TrimSpace(s[i+1:])
	}
	word = strings.Trim(word, ".,!?:;\"'")
	if word != "start" && word != "launch" {
		return "", false
	}
	return strings.TrimLeft(rest, " .,:;-"), true
}

func extractStartRef(rem string) string {
	rem = strings.TrimSpace(rem)
	if m := urlRef.FindString(rem); m != "" {
		return strings.TrimRight(m, ".,;:!?)'\"")
	}
	if m := handleRef.FindStringSubmatch(rem); m != nil {
		return strings.ToLower(strings.TrimRight(m[1], ".,;:!?)'\""))
	}
	lower := strings.ToLower(rem)
	if theMission.MatchString(lower) {
		for _, m := range theMission.FindAllStringSubmatch(lower, -1) {
			if !startTokens[m[1]] {
				return strings.Trim(m[1], ".,;:!?)'\"")
			}
		}
	}
	if namedMiss.MatchString(lower) {
		for _, m := range namedMiss.FindAllStringSubmatch(lower, -1) {
			if !startTokens[m[1]] {
				return strings.Trim(m[1], ".,;:!?)'\"")
			}
		}
	}
	if m := ticketRef.FindString(rem); m != "" {
		return m
	}
	fallback := hostClause.ReplaceAllString(lower, "")
	fields := strings.FieldsFunc(fallback, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') })
	for _, tok := range fields {
		if startTokens[tok] || len(tok) < 2 {
			continue
		}
		return tok
	}
	return ""
}

func resolveStartRef(records []mission.Record, ref string) (mission.Record, error) {
	ref = strings.TrimSpace(ref)
	ref = strings.Trim(ref, ".,;:!?)'\"")
	if ref == "" {
		return mission.Record{}, mission.Problem("usage", "empty mission reference")
	}
	if strings.Contains(ref, "://") {
		want := strings.TrimRight(ref, "/")
		var matches []mission.Record
		for _, r := range records {
			if r.State.Ticket != nil && strings.EqualFold(strings.TrimRight(r.State.Ticket.URL, "/"), want) {
				matches = append(matches, r)
			}
		}
		return oneStartMatch(ref, matches)
	}
	if strings.Contains(ref, "/") {
		for _, r := range records {
			if strings.EqualFold(r.Handle, ref) {
				return r, nil
			}
		}
		return mission.Record{}, mission.Problem("not_found", "no mission %s in the ledger", ref)
	}
	lower := strings.ToLower(ref)
	var matches []mission.Record
	for _, r := range records {
		match := strings.EqualFold(r.Mission.Slug, ref) || strings.EqualFold(r.Mission.Title, ref)
		if !match && r.State.Ticket != nil {
			match = strings.EqualFold(r.State.Ticket.ID, ref) || strings.EqualFold(strings.TrimRight(r.State.Ticket.URL, "/"), lower)
		}
		if match {
			matches = append(matches, r)
		}
	}
	return oneStartMatch(ref, matches)
}

func oneStartMatch(ref string, matches []mission.Record) (mission.Record, error) {
	if len(matches) == 0 {
		return mission.Record{}, mission.Problem("not_found", "no mission %s in the ledger", ref)
	}
	if len(matches) > 1 {
		candidates := handles(matches)
		slices.Sort(candidates)
		return mission.Record{}, &AmbiguousError{what: ref, candidates: candidates}
	}
	return matches[0], nil
}
