package delegate

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type DelegateInput struct {
	Sender  string `json:"sender"`
	Source  int64  `json:"source"`
	To      string `json:"to,omitempty"`
	Mission string `json:"mission,omitempty"`
	PR      string `json:"pr,omitempty"`
	Text    string `json:"text,omitempty"`
}

type DelegateOutcome struct {
	Target     string   `json:"target,omitempty"`
	Recipient  string   `json:"recipient,omitempty"`
	Mission    string   `json:"mission,omitempty"`
	Channel    string   `json:"channel,omitempty"`
	Source     int64    `json:"source"`
	Delivery   int64    `json:"delivery,omitempty"`
	Receipt    int64    `json:"receipt,omitempty"`
	Duplicate  bool     `json:"duplicate"`
	State      string   `json:"state,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Question   int64    `json:"question,omitempty"`
	Next       string   `json:"next,omitempty"`
}

type Delegator struct {
	Ledger      *ledger.Ledger
	Store       bus.Store
	Delegations bus.Delegator
}

type ambiguousError struct {
	what       string
	candidates []string
}

func (e *ambiguousError) Error() string {
	return fmt.Sprintf("%s matches %s", e.what, strings.Join(e.candidates, ", "))
}

var (
	prNumberRef = regexp.MustCompile(`^(?:pr\s*)?#?([0-9]+)$`)
	prURLRef    = regexp.MustCompile(`^(?:https?://)?[^/\s]+/([^/\s]+)/([^/\s]+)/pull/([0-9]+)`)
	prRepoRef   = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9._-]*/)?([A-Za-z0-9][A-Za-z0-9._-]*)#([0-9]+)$`)
)

func (d *Delegator) Delegate(ctx context.Context, in DelegateInput) (DelegateOutcome, error) {
	if in.Source <= 0 {
		return DelegateOutcome{}, mission.Problem("usage", "delegate needs the general's request: --source MESSAGE")
	}
	got, err := d.Store.Read(ctx, bus.ReadFilter{After: in.Source - 1, Before: in.Source + 1, Limit: 1})
	if err != nil {
		return DelegateOutcome{}, err
	}
	var source bus.Message
	for _, m := range got {
		if m.ID == in.Source {
			source = m
		}
	}
	if source.ID == 0 {
		return DelegateOutcome{}, mission.Problem("not_found", "message #%d does not exist", in.Source)
	}
	if err := bus.CheckDelegationSource(source, in.Sender); err != nil {
		return DelegateOutcome{}, ledger.BusError(err)
	}
	if existing, err := d.Delegations.DelegationOf(ctx, in.Source); err == nil {
		res, err := d.Delegations.Delegate(ctx, bus.DelegateInput{Sender: existing.Sender, Recipient: existing.Recipient, Source: existing.Source, Channel: existing.Channel, Mission: existing.Mission})
		if err != nil {
			return DelegateOutcome{}, ledger.BusError(err)
		}
		return outcomeFrom(res), nil
	} else if !bus.DelegationNotFound(err) {
		return DelegateOutcome{}, err
	}
	records, err := d.Ledger.Records.List()
	if err != nil {
		return DelegateOutcome{}, err
	}
	user, _, _ := strings.Cut(in.Sender, "/")
	profile, record, err := resolveDelegateTarget(records, in, user)
	var ambiguous *ambiguousError
	if errors.As(err, &ambiguous) {
		qid, qerr := d.clarify(ctx, in.Source, in.Sender, ambiguous)
		if qerr != nil {
			return DelegateOutcome{}, ledger.BusError(qerr)
		}
		out := DelegateOutcome{Source: in.Source, State: "clarify", Candidates: ambiguous.candidates, Question: qid}
		return out, mission.Problem("ambiguous_target", "%v for request #%d; asked in the request's chat and sent nothing", ambiguous, in.Source)
	}
	if err != nil {
		return DelegateOutcome{}, err
	}
	recipient := user + "/" + profile
	res, err := d.Delegations.Delegate(ctx, bus.DelegateInput{Sender: in.Sender, Recipient: recipient, Source: in.Source, Channel: "m/" + record.Handle, Mission: record.Handle, Note: in.Text})
	if err != nil {
		return DelegateOutcome{}, ledger.BusError(err)
	}
	out := outcomeFrom(res)
	out.Recipient = recipient
	return out, nil
}

func outcomeFrom(res bus.DelegationResult) DelegateOutcome {
	out := DelegateOutcome{
		Target:    bus.DelegationProfile(res.Delegation.Recipient),
		Recipient: res.Delegation.Recipient,
		Mission:   res.Delegation.Mission,
		Channel:   res.Delegation.Channel,
		Source:    res.Delegation.Source,
		Delivery:  res.Delivery.ID,
		Receipt:   res.Receipt.ID,
		Duplicate: res.Duplicate,
		State:     res.Delegation.State,
	}
	if out.Delivery != 0 {
		out.Next = "mission read " + strconv.FormatInt(out.Delivery, 10)
	}
	return out
}

func (d *Delegator) clarify(ctx context.Context, source int64, sender string, ambiguous *ambiguousError) (int64, error) {
	text := fmt.Sprintf("Which mission do you mean for request #%d: %s? Nothing was sent.", source, strings.Join(ambiguous.candidates, ", "))
	request, err := requested(ctx, d.Store, source)
	if err != nil {
		return 0, err
	}
	p, err := d.Store.Post(ctx, bus.PostInput{
		Channel:        request.Channel,
		Author:         sender,
		Text:           text,
		Labels:         map[string]string{"kind": "delegation-clarify"},
		Reserved:       true,
		IdempotencyKey: "delegation/" + strconv.FormatInt(source, 10) + "/clarify",
	})
	if err != nil {
		return 0, err
	}
	return p.Message.ID, nil
}

func resolveDelegateTarget(records []mission.Record, in DelegateInput, user string) (string, mission.Record, error) {
	var chosen *mission.Record
	if in.Mission != "" {
		r, err := resolveMissionRef(records, in.Mission)
		if err != nil {
			return "", mission.Record{}, err
		}
		chosen = &r
	} else if in.PR != "" {
		r, err := resolvePRRef(records, in.PR)
		if err != nil {
			return "", mission.Record{}, err
		}
		chosen = &r
	}
	if in.To != "" {
		profile := strings.TrimSpace(in.To)
		if owner, rest, ok := strings.Cut(profile, "/"); ok {
			if owner != user {
				return "", mission.Record{}, mission.Problem("forbidden", "%s is not %s's clone", profile, user)
			}
			profile = rest
		}
		if suffix, role, ok := shortClone(profile); ok {
			if chosen == nil {
				return "", mission.Record{}, mission.Problem("usage", "%s needs a mission; pass --mission REPO/SLUG or --pr REF", profile)
			}
			profile = shortProfile(*chosen, role, suffix)
		}
		slug, role, ok := cloneParts(profile)
		if !ok {
			return "", mission.Record{}, mission.Problem("not_found", "%q is not a captain, trooper, scout or judge", in.To)
		}
		if chosen == nil {
			matches := bySlug(records, slug)
			if len(matches) == 0 {
				return "", mission.Record{}, mission.Problem("not_found", "no mission named %s in the ledger", slug)
			}
			if len(matches) > 1 {
				return "", mission.Record{}, &ambiguousError{what: profile, candidates: handles(matches)}
			}
			chosen = &matches[0]
		} else if chosen.Mission.Slug != slug {
			return "", mission.Record{}, mission.Problem("not_found", "%s is not a clone of %s", profile, chosen.Handle)
		}
		if err := verifyClone(*chosen, profile, role); err != nil {
			return "", mission.Record{}, err
		}
		return profile, *chosen, nil
	}
	if chosen == nil {
		return "", mission.Record{}, mission.Problem("usage", "delegate needs a clone, mission or PR: --to CLONE, --mission REPO/SLUG or --pr REF")
	}
	return ledger.CaptainName(*chosen), *chosen, nil
}

func shortClone(profile string) (string, mission.Role, bool) {
	if profile == "captain" {
		return "", mission.RoleCaptain, true
	}
	for _, role := range []mission.Role{mission.RoleTrooper, mission.RoleScout, mission.RoleJudge} {
		if rest, ok := strings.CutPrefix(profile, string(role)+"-"); ok && digits(rest) {
			return "-" + rest, role, true
		}
	}
	return "", "", false
}

func shortProfile(r mission.Record, role mission.Role, suffix string) string {
	if role == mission.RoleCaptain {
		return ledger.CaptainName(r)
	}
	return string(role) + "-" + r.Mission.Slug + suffix
}

func cloneParts(profile string) (string, mission.Role, bool) {
	role, err := mission.RoleOf(profile)
	if err != nil || (role != mission.RoleCaptain && role != mission.RoleTrooper && role != mission.RoleScout && role != mission.RoleJudge) {
		return "", "", false
	}
	if role == mission.RoleCaptain {
		return strings.TrimPrefix(profile, "captain-"), role, true
	}
	rest := strings.TrimPrefix(profile, string(role)+"-")
	i := strings.LastIndex(rest, "-")
	if i <= 0 {
		return "", "", false
	}
	return rest[:i], role, true
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func verifyClone(r mission.Record, profile string, role mission.Role) error {
	switch role {
	case mission.RoleCaptain:
		if profile != ledger.CaptainName(r) {
			return mission.Problem("not_found", "%s is not the captain of %s", profile, r.Handle)
		}
	case mission.RoleJudge:
	case mission.RoleTrooper, mission.RoleScout:
		if !attempted(r, profile) {
			return mission.Problem("not_found", "no recorded run of %s in %s", profile, r.Handle)
		}
	default:
		return mission.Problem("not_found", "%s is not a clone", profile)
	}
	return nil
}

func attempted(r mission.Record, profile string) bool {
	for _, a := range r.State.Attempts {
		if a.Agent == profile || bus.DelegationProfile(a.Agent) == profile {
			return true
		}
	}
	return false
}

func bySlug(records []mission.Record, slug string) []mission.Record {
	var out []mission.Record
	for _, r := range records {
		if r.Mission.Slug == slug {
			out = append(out, r)
		}
	}
	return out
}

func handles(records []mission.Record) []string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.Handle
	}
	slices.Sort(out)
	return out
}

func resolveMissionRef(records []mission.Record, ref string) (mission.Record, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return mission.Record{}, mission.Problem("usage", "empty mission reference")
	}
	if strings.Contains(ref, "/") {
		for _, r := range records {
			if r.Handle == ref {
				return r, nil
			}
		}
		return mission.Record{}, mission.Problem("not_found", "no mission %s in the ledger", ref)
	}
	matches := bySlug(records, ref)
	if len(matches) == 0 {
		return mission.Record{}, mission.Problem("not_found", "no mission named %s in the ledger", ref)
	}
	if len(matches) > 1 {
		return mission.Record{}, &ambiguousError{what: ref, candidates: handles(matches)}
	}
	return matches[0], nil
}

func parsePRRef(ref string) (int, string, error) {
	ref = strings.TrimSpace(ref)
	lower := strings.ToLower(ref)
	if m := prNumberRef.FindStringSubmatch(lower); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, "", nil
	}
	if m := prURLRef.FindStringSubmatch(lower); m != nil {
		n, _ := strconv.Atoi(m[3])
		return n, m[2], nil
	}
	if m := prRepoRef.FindStringSubmatch(lower); m != nil {
		n, _ := strconv.Atoi(m[2])
		return n, m[1], nil
	}
	return 0, "", fmt.Errorf("PR reference %q is not a number, owner/repo#N or pull request URL", ref)
}

func resolvePRRef(records []mission.Record, ref string) (mission.Record, error) {
	number, repo, err := parsePRRef(ref)
	if err != nil {
		return mission.Record{}, mission.Problem("usage", "%v", err)
	}
	var matches []mission.Record
	for _, r := range records {
		pr := r.State.PullRequest
		if pr == nil {
			continue
		}
		if pr.Number != number && !strings.HasSuffix(strings.TrimRight(pr.URL, "/"), fmt.Sprintf("/pull/%d", number)) {
			continue
		}
		if repo != "" && !strings.EqualFold(r.Mission.Repo, repo) {
			repoName := r.Mission.Repo
			if i := strings.LastIndex(r.Handle, "/"); i >= 0 {
				repoName = r.Handle[:i]
			}
			if !strings.EqualFold(repoName, repo) {
				continue
			}
		}
		matches = append(matches, r)
	}
	if len(matches) == 0 {
		return mission.Record{}, mission.Problem("not_found", "no mission in the ledger matches PR %s", ref)
	}
	if len(matches) > 1 {
		return mission.Record{}, &ambiguousError{what: "PR " + ref, candidates: handles(matches)}
	}
	return matches[0], nil
}
