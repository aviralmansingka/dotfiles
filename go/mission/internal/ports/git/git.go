package git

import "mission.local/prototype/internal/domain/mission"

type Checkouts interface {
	Common(cwd string) (string, error)
	Checkout(cwd string) (root, gitDir string, err error)
	Branch(cwd string) (string, error)
	State(cwd, branch string) (mission.CheckoutState, error)
}

type Refs interface {
	Ref(checkout, name string) (string, error)
	ValidBranch(checkout, name string) error
	Owner(checkout, branch string) (string, error)
	Holder(checkout, branch string) (string, error)
}

type Host interface {
	Machine() string
}

type Identity interface {
	UserName() (string, error)
}
