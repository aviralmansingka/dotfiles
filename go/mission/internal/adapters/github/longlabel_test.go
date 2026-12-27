package github

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
	"mission.local/prototype/internal/ports/missions/specmd"
)

func issueOf(t *testing.T, s *Specs, tk mission.Ticket, key string) ghIssue {
	t.Helper()
	api, err := s.api(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := api.issue(tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if key == "" {
		return parent
	}
	subs, err := list[ghIssue](api, "/issues/"+tk.ID+"/sub_issues?")
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range subs {
		if k, _ := specmd.Key(sub.Title); k == key {
			return sub
		}
	}
	t.Fatalf("no issue %s", key)
	return ghIssue{}
}

func labelNamesOf(it ghIssue) []string {
	var out []string
	for _, l := range it.Labels {
		out = append(out, l.Name)
	}
	return out
}

func TestTheFakeRefusesAnOverlongLabelWithoutChanges(t *testing.T) {
	s, gh := fakeSpecs(t, "")
	ctx := context.Background()
	tk, err := s.Publish(ctx, missionstest.SmokeSpec(), nil)
	if err != nil {
		t.Fatal(err)
	}
	api, err := s.api(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := issueOf(t, s, tk, "S01")
	long := "model:" + strings.Repeat("m", 45)
	err = api.request("PATCH", "/issues/"+strconv.Itoa(before.Number), map[string]any{"title": "Changed", "labels": []string{long}}, nil)
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("overlong label error = %v, want a 422", err)
	}
	after := issueOf(t, s, tk, "S01")
	if after.Title != before.Title || !reflect.DeepEqual(labelNamesOf(after), labelNamesOf(before)) {
		t.Fatalf("issue changed after the refusal: %+v", after)
	}
	err = api.request("POST", "/issues", map[string]any{"title": "New", "body": "", "labels": []string{long}}, nil)
	if err == nil || !strings.Contains(err.Error(), "422") || gh.Count() != 6 {
		t.Fatalf("overlong label on create = %v, %d issues", err, gh.Count())
	}
}

func TestLongLabelsGoToTheHiddenLine(t *testing.T) {
	s, gh := fakeSpecs(t, "")
	ctx := context.Background()
	spec := missionstest.SmokeSpec()
	spec.Mission.Labels["captain_model"] = strings.Repeat("c", 45)
	spec.Mission.Steps[0].Labels["model"] = strings.Repeat("m", 44)
	spec.Mission.Steps[1].Labels["model"] = strings.Repeat("n", 45)
	spec.Mission.Steps[1].Labels["judge_model"] = strings.Repeat("j", 39)
	spec.Mission.Steps[2].Labels["vendor"] = strings.Repeat("v", 46)
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range gh.Issues() {
		for _, l := range it.Labels {
			if utf8.RuneCountInString(l) > labelLimit {
				t.Fatalf("issue #%d sent the overlong label %q", it.Number, l)
			}
		}
	}
	parent := issueOf(t, s, tk, "")
	_, pm, ok := splitMeta(parent.Body)
	if !ok || pm.Labels["captain_model"] != strings.Repeat("c", 45) || slices.Contains(labelNamesOf(parent), "captain_model:"+strings.Repeat("c", 45)) {
		t.Fatalf("parent labels %v, hidden %v", labelNamesOf(parent), pm.Labels)
	}
	s01 := issueOf(t, s, tk, "S01")
	_, m01, _ := splitMeta(s01.Body)
	if !slices.Contains(labelNamesOf(s01), "model:"+strings.Repeat("m", 44)) || len(m01.Labels) != 0 {
		t.Fatalf("S01 labels %v, hidden %v", labelNamesOf(s01), m01.Labels)
	}
	s02 := issueOf(t, s, tk, "S02")
	_, m02, _ := splitMeta(s02.Body)
	if slices.ContainsFunc(labelNamesOf(s02), func(l string) bool { return strings.HasPrefix(l, "model:") || strings.HasPrefix(l, "judge_model:") }) ||
		m02.Labels["model"] != strings.Repeat("n", 45) || m02.Labels["judge_model"] != strings.Repeat("j", 39) {
		t.Fatalf("S02 labels %v, hidden %v", labelNamesOf(s02), m02.Labels)
	}
	s03 := issueOf(t, s, tk, "S03")
	_, m03, _ := splitMeta(s03.Body)
	if m03.Labels["vendor"] != strings.Repeat("v", 46) || slices.ContainsFunc(labelNamesOf(s03), func(l string) bool { return strings.HasPrefix(l, "vendor:") }) {
		t.Fatalf("S03 labels %v, hidden %v", labelNamesOf(s03), m03.Labels)
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if specmd.Hash(snap.Spec.Mission) != specmd.Hash(spec.Mission) || snap.Spec.Handle != spec.Handle {
		t.Fatalf("fetched spec differs:\n got %+v\nwant %+v", snap.Spec.Mission, spec.Mission)
	}
	if got := snap.Spec.Mission.Labels; !reflect.DeepEqual(got, spec.Mission.Labels) {
		t.Fatalf("mission labels %v, want %v", got, spec.Mission.Labels)
	}
	for i, st := range snap.Spec.Mission.Steps {
		if !reflect.DeepEqual(st.Labels, spec.Mission.Steps[i].Labels) {
			t.Fatalf("step %s labels %v, want %v", st.ID, st.Labels, spec.Mission.Steps[i].Labels)
		}
	}
	patches := gh.Requests("PATCH issue")
	again, err := s.Publish(ctx, spec, &tk)
	if err != nil {
		t.Fatal(err)
	}
	if again.BlockHash != tk.BlockHash || gh.Requests("PATCH issue") != patches {
		t.Fatalf("republish changed issues: %d patches", gh.Requests("PATCH issue")-patches)
	}
}

func TestLabelLengthIsCountedInCharacters(t *testing.T) {
	s, _ := fakeSpecs(t, "")
	ctx := context.Background()
	ascii44, ascii45 := strings.Repeat("a", 44), strings.Repeat("b", 45)
	wide44, wide45 := strings.Repeat("é", 44), strings.Repeat("ç", 45)
	if len(wide44) <= labelLimit {
		t.Fatalf("the wide name is %d bytes, want more than %d", len(wide44), labelLimit)
	}
	spec := missionstest.SmokeSpec()
	spec.Mission.Steps[0].Labels["model"] = ascii44
	spec.Mission.Steps[1].Labels["model"] = ascii45
	spec.Mission.Steps[2].Labels["model"] = wide44
	spec.Mission.Steps[3].Labels["model"] = wide45
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"S01": ascii44, "S03": wide44} {
		it := issueOf(t, s, tk, key)
		_, m, _ := splitMeta(it.Body)
		if !slices.Contains(labelNamesOf(it), "model:"+want) || len(m.Labels) != 0 {
			t.Fatalf("%s labels %v, hidden %v", key, labelNamesOf(it), m.Labels)
		}
	}
	for key, want := range map[string]string{"S02": ascii45, "S04": wide45} {
		it := issueOf(t, s, tk, key)
		_, m, _ := splitMeta(it.Body)
		if slices.Contains(labelNamesOf(it), "model:"+want) || m.Labels["model"] != want {
			t.Fatalf("%s labels %v, hidden %v", key, labelNamesOf(it), m.Labels)
		}
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if specmd.Hash(snap.Spec.Mission) != specmd.Hash(spec.Mission) {
		t.Fatalf("fetched spec differs: %+v", snap.Spec.Mission)
	}
}

func TestShorteningALabelClearsTheHiddenValue(t *testing.T) {
	s, _ := fakeSpecs(t, "")
	ctx := context.Background()
	spec := missionstest.SmokeSpec()
	long := strings.Repeat("m", 45)
	spec.Mission.Labels["captain_model"] = strings.Repeat("c", 45)
	spec.Mission.Steps[1].Labels["model"] = long
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	next := missionstest.SmokeSpec()
	next.Mission.Labels["captain_model"] = "short"
	next.Mission.Steps[1].Labels["model"] = "short"
	if _, err := s.Publish(ctx, next, &tk); err != nil {
		t.Fatal(err)
	}
	parent := issueOf(t, s, tk, "")
	_, pm, _ := splitMeta(parent.Body)
	if len(pm.Labels) != 0 || !slices.Contains(labelNamesOf(parent), "captain_model:short") {
		t.Fatalf("parent labels %v, hidden %v", labelNamesOf(parent), pm.Labels)
	}
	s02 := issueOf(t, s, tk, "S02")
	_, sm, _ := splitMeta(s02.Body)
	if len(sm.Labels) != 0 || !slices.Contains(labelNamesOf(s02), "model:short") {
		t.Fatalf("S02 labels %v, hidden %v", labelNamesOf(s02), sm.Labels)
	}
	plain := missionstest.SmokeSpec()
	if _, err := s.Publish(ctx, plain, &tk); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if specmd.Hash(snap.Spec.Mission) != specmd.Hash(plain.Mission) || snap.Spec.Mission.Labels["captain_model"] != "" {
		t.Fatalf("default left labels %v", snap.Spec.Mission.Labels)
	}
	parent, s02 = issueOf(t, s, tk, ""), issueOf(t, s, tk, "S02")
	if _, pm, _ = splitMeta(parent.Body); len(pm.Labels) != 0 {
		t.Fatalf("parent keeps hidden %v", pm.Labels)
	}
	if _, sm, _ = splitMeta(s02.Body); len(sm.Labels) != 0 {
		t.Fatalf("S02 keeps hidden %v", sm.Labels)
	}
	if slices.Contains(labelNamesOf(s02), "model:short") {
		t.Fatalf("S02 keeps the old model label %v", labelNamesOf(s02))
	}
}

func TestAHandSetLabelWinsOverAHiddenValue(t *testing.T) {
	s, _ := fakeSpecs(t, "")
	ctx := context.Background()
	spec := missionstest.SmokeSpec()
	long := strings.Repeat("m", 45)
	spec.Mission.Steps[1].Labels["model"] = long
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	api, err := s.api(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s02 := issueOf(t, s, tk, "S02")
	names := append(labelNamesOf(s02), "model:hand")
	if err := api.request("PATCH", "/issues/"+strconv.Itoa(s02.Number), map[string]any{"labels": names}, nil); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Spec.Mission.Steps[1].Labels["model"]; got != "hand" {
		t.Fatalf("model %q, want the label set by hand", got)
	}
	if _, err := s.Publish(ctx, snap.Spec, &tk); err != nil {
		t.Fatal(err)
	}
	_, sm, _ := splitMeta(issueOf(t, s, tk, "S02").Body)
	if len(sm.Labels) != 0 {
		t.Fatalf("S02 keeps hidden %v", sm.Labels)
	}
	if snap, err = s.Fetch(ctx, tk, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := snap.Spec.Mission.Steps[1].Labels["model"]; got != "hand" {
		t.Fatalf("model %q after republish", got)
	}
}

func TestEditingAStepKeepsTheHiddenModel(t *testing.T) {
	s, gh := fakeSpecs(t, "")
	ctx := context.Background()
	spec := missionstest.SmokeSpec()
	long := strings.Repeat("m", 45)
	spec.Mission.Steps[1].Labels["model"] = long
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Edit(tk, "S02", "", "New text from GitHub.\n\n## Acceptance\nStill holds.\n\n## Checks\n- `nonempty-artifact`\n"); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	st := snap.Spec.Mission.Steps[1]
	if st.Instructions != "New text from GitHub." || st.Acceptance != "Still holds." || st.Labels["model"] != long {
		t.Fatalf("step %+v", st)
	}
}

func TestAnAdoptedIssueGetsTheHiddenLineOnlyWhenALabelIsTooLong(t *testing.T) {
	s, gh := fakeSpecs(t, "")
	ctx := context.Background()
	body := "Login loops on Safari.\n\nSeen since Monday."
	tk := gh.Open("Fix the login page", body)
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	m := snap.Spec.Mission
	m.Repo, m.Slug, m.ID, m.Kind = "sandbox", "fix-login", "mission-hand", "research"
	m.Steps = []mission.Step{specmd.WholeStep()}
	spec := missions.Spec{Handle: "sandbox/fix-login", Mission: m}
	count := gh.Count()
	got, err := s.Publish(ctx, spec, &tk)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != tk.URL || gh.Count() != count {
		t.Fatalf("published %+v over %d issues", got, gh.Count())
	}
	parent := issueOf(t, s, got, "")
	if parent.Body != body || strings.Contains(parent.Body, "<!-- mission ") {
		t.Fatalf("adopted issue body %q", parent.Body)
	}
	next := spec
	next.Mission.Labels = mission.Labels{"captain_model": strings.Repeat("c", 40)}
	if got, err = s.Publish(ctx, next, &got); err != nil {
		t.Fatal(err)
	}
	parent = issueOf(t, s, got, "")
	if !strings.HasPrefix(parent.Body, body) || !strings.Contains(parent.Body, `"captain_model":"`+strings.Repeat("c", 40)+`"`) {
		t.Fatalf("adopted issue body %q", parent.Body)
	}
	snap, err = s.Fetch(ctx, got, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Spec.Mission; got.Goal != m.Goal || got.Body != m.Body || got.Labels["captain_model"] != strings.Repeat("c", 40) {
		t.Fatalf("fetched adopted mission %+v", got)
	}
	short := spec
	short.Mission.Labels = mission.Labels{"captain_model": "short"}
	if got, err = s.Publish(ctx, short, &got); err != nil {
		t.Fatal(err)
	}
	parent = issueOf(t, s, got, "")
	if !strings.HasPrefix(parent.Body, body) || strings.Contains(parent.Body, `"captain_model"`) {
		t.Fatalf("adopted issue body %q", parent.Body)
	}
	snap, err = s.Fetch(ctx, got, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Spec.Mission; got.Goal != m.Goal || got.Body != m.Body || got.Labels["captain_model"] != "short" {
		t.Fatalf("fetched adopted mission %+v", got)
	}
}
