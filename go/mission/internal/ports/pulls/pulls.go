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

type Reader interface {
	Read(ctx context.Context, repo string, number int) (Item, error)
}
