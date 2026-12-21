package main

type opt struct {
	label, detail string
	rec           bool
}

type decision struct {
	step, short, q, ctx string
	opts                []opt
	multi               bool
	asker, role, at     string
	pick                []int
	other, note, when   string
}

func (d decision) answered() bool { return d.when != "" }

func (d decision) picked(i int) bool {
	for _, p := range d.pick {
		if p == i {
			return true
		}
	}
	return false
}

var storage = decision{
	step: "S02", short: "where options live",
	q:   "Where should a decision keep its options?",
	ctx: "Today they are `- option` lines in the text and the answer is free text.",
	opts: []opt{
		{label: "Labels on the post", detail: "flat k=v, one per option; no newlines; --label filters them"},
		{label: "A JSON body on the post", detail: "one typed field; old clients still read the text fallback", rec: true},
		{label: "A sidecar file in the mission dir", detail: "like the legacy asks/*.json; off the bus"},
	},
	asker: "captain", role: "CAP", at: "08:33",
}

var storageDone = func() decision {
	d := storage
	d.pick, d.note, d.when = []int{1}, "Keep the text fallback so mission read still shows the options.", "08:41"
	return d
}()

var gates = decision{
	step: "S03", short: "merge gates",
	q:     "Which checks gate the merge for S03?",
	ctx:   "Pick any. The captain waits on each before it asks for review.",
	multi: true,
	opts: []opt{
		{label: "go test ./...", detail: "about 90s", rec: true},
		{label: "holo-drive tapes", detail: "renders every .drive; about 4m", rec: true},
		{label: "nix flake check", detail: "slow on a cold store"},
		{label: "CI result only", detail: "skip local checks"},
	},
	asker: "captain", role: "CAP", at: "08:35",
}

var gatesDone = func() decision {
	d := gates
	d.pick, d.note, d.when = []int{0, 1}, "Skip nix here; CI runs it.", "08:44"
	return d
}()

var emptyCopy = decision{
	step: "S02", short: "empty view copy",
	q:     "What should the Decisions view say when nothing waits?",
	ctx:   "One line under the header. Plain words, no emoji.",
	asker: "trooper-1", role: "T01", at: "08:36",
}

var emptyDone = func() decision {
	d := emptyCopy
	d.other, d.when = "Nothing waits on you. Answered decisions stay below.", "08:46"
	return d
}()

var keepAsk = decision{
	step: "S01", short: "keep mission ask",
	q:   "Keep `mission ask` or add `mission decide`?",
	ctx: "",
	opts: []opt{
		{label: "Keep mission ask, add --multi", rec: true},
		{label: "Add mission decide"},
	},
	asker: "captain", role: "CAP", at: "07:58",
	pick: []int{0}, note: "Fewer verbs.", when: "08:02",
}
