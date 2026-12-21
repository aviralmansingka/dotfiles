package bus

import "testing"

func TestDecisionOptionsReadsTheTextOfAnOlderDecision(t *testing.T) {
	m := Message{Text: "@aviral Which branch?\n- main; cost one day\n- dev\nRecommendation: dev"}
	opts, multi := DecisionOptions(m)
	if multi || len(opts) != 2 || opts[0].Label != "main" || opts[0].Detail != "cost one day" || opts[0].Recommended || !opts[1].Recommended {
		t.Fatalf("options = %+v multi=%v", opts, multi)
	}
	if q := DecisionQuestion(m); q != "Which branch?" {
		t.Fatalf("question = %q", q)
	}
	if got := Picks(map[string]string{LabelPick: "3, 1,x"}); len(got) != 2 || got[0] != 3 || got[1] != 1 {
		t.Fatalf("picks = %v", got)
	}
}
