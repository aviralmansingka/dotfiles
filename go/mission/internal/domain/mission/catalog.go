package mission

type CheckoutState string

const (
	CheckoutNone     CheckoutState = ""
	CheckoutSame     CheckoutState = "same"
	CheckoutDetached CheckoutState = "detached"
	CheckoutDirty    CheckoutState = "dirty"
	CheckoutOther    CheckoutState = "other"
)

type SessionHeader struct {
	Type      string
	ID        string
	Cwd       string
	HeaderErr error `json:"-"`
}

type Catalog interface {
	Common(cwd string) (string, error)
	Branch(cwd string) (string, error)
	State(cwd, branch string) (CheckoutState, error)
	Holder(checkout, branch string) (string, error)
	Ref(checkout, name string) (string, error)
	ValidBranch(checkout, name string) error
	Checkout(cwd string) (root, gitDir string, err error)
	Owner(checkout, branch string) (string, error)
	SessionHeader(file string) (SessionHeader, error)
	Machine() string
	CommitsSince(cwd, since string) (string, error)
	Uncommitted(cwd string) (string, error)
	UserName() (string, error)
}

type Workspace interface {
	CreateBranch(checkout, branch, base string) error
	MarkOwner(checkout, branch, owner string) error
	Ensure(checkout, cwd, branch string) error
	Cut(cwd, branch, base string) error
	Switch(cwd, branch string) error
	ResetStep(cwd, branch, base string) error
	SquashStep(cwd, branch, into, base, tip, title, body string) error
	DeleteBranch(cwd, branch string) error
}
