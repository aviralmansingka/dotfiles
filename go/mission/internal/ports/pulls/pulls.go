package pulls

import "context"

type Pull struct {
	URL    string
	Number int
}

type Draft struct {
	Origin, Head, Base, Title, Body string
}

type Host interface {
	Find(ctx context.Context, origin, head, base, tip string) (*Pull, error)
	Open(ctx context.Context, d Draft) (Pull, error)
}

type Item struct {
	Repo   string
	Number int
	URL    string
	Pull   bool
	Closed bool
	Merged bool
}

type Mergeable string

const (
	MergeableUnknown  Mergeable = ""
	MergeableClean    Mergeable = "clean"
	MergeableConflict Mergeable = "conflict"
)

type Status struct {
	Item
	Head      string
	Base      string
	Mergeable Mergeable
	Queued    bool
	Running   bool
	Passed    int
	Failed    []string
	Changes   []string
	Stale     []string
}

type Reader interface {
	Read(ctx context.Context, repo string, number int) (Item, error)
	Look(ctx context.Context, repo string, number int) (Status, error)
}
