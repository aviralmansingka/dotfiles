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
