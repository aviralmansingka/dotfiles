package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The OpenBao host-identity vocabulary. Every name, path, and lifetime is
// derived here, so the adapter can send it without deciding any of it, and two
// hosts can never land on the same role, policy, or KV prefix.
const (
	// HostKVPathPrefix is the KV v2 data prefix every per-host secret lives under.
	// The next path segment is the host's AppRole name (`fleet-host-<id>`): the
	// fixed `fleet-host` policy (nix/services/openbao-fleet-host-policy.hcl)
	// templates that segment on the role name OpenBao records at login, so the
	// directory a host may read is the role it logged in as.
	HostKVPathPrefix = "secret/data/hosts/"
	// HostMetadataPathPrefix is the KV v2 metadata prefix for the same tree.
	HostMetadataPathPrefix = "secret/metadata/hosts/"
	// RoleClaimPathPrefix is the non-secret ownership record for one AppRole. It
	// is what a second host collides with, and it holds no credential.
	RoleClaimPathPrefix = "secret/data/fleet/identity/roles/"
	// HostRolePrefix is prepended to the host identity, so the role of a host
	// carries its identity in its name.
	HostRolePrefix = "fleet-host-"
	// FleetHostPolicyName is the one ACL policy every fleet host role carries.
	// The service never writes it: Nix renders it and `openbao-hosts converge`
	// loads it, and the service's own policy lets it attach exactly this value
	// and nothing else (`allowed_parameters` on auth/approle/role/fleet-host-*).
	FleetHostPolicyName = "fleet-host"
	// LegacyHostPolicyPrefix names the per-host policies the service used to
	// author (`fleet-policy-<id>`). Nothing writes one any more; the name stays
	// only so a test can prove no code path does.
	LegacyHostPolicyPrefix = "fleet-policy-"
	// AppRolePathPrefix is the AppRole mount path.
	AppRolePathPrefix = "auth/approle/role/"
	// SecretIDPathSuffix is appended to a role path to mint or rotate a SecretID.
	SecretIDPathSuffix = "/secret-id"
	// RoleIDPathSuffix is appended to a role path to read its RoleID, which a
	// host needs beside its SecretID to log in. A RoleID is not a secret.
	RoleIDPathSuffix = "/role-id"
	// AppRoleLoginPath is the login endpoint.
	AppRoleLoginPath = "auth/approle/login"
	// WrappingUnwrapPath unwraps a response-wrapped token. It is the only endpoint
	// that consumes a wrapping token, and OpenBao consumes it exactly once.
	WrappingUnwrapPath = "sys/wrapping/unwrap"
	// TokenRenewPath renews the token already in hand.
	TokenRenewPath = "auth/token/renew-self"
	// TokenAccessorsPath lists every issued token accessor (LIST, with `?list=true`
	// appended by the adapter). It is the only way to find an already-issued token:
	// neither an AppRole nor a policy holds a reference to the tokens it produced.
	TokenAccessorsPath = "auth/token/accessors"
	// TokenLookupAccessorPath reports the policies one accessor carries, so a
	// teardown can attribute a token to this host without ever reading its value.
	TokenLookupAccessorPath = "auth/token/lookup-accessor"
	// TokenRevokeAccessorPath invalidates one issued token by accessor. This is the
	// call that actually cuts off a session handed out before the teardown began.
	TokenRevokeAccessorPath = "auth/token/revoke-accessor"
)

// Token lifetimes. The hard maximum is the step's own bound: a host token is
// never valid for longer than 900 seconds, so a leaked token expires while an
// operator can still see the job that minted it.
const (
	// AuthorizationTokenTTL is the requested lifetime of a host token.
	AuthorizationTokenTTL = 10 * time.Minute
	// MaxAuthorizationTokenTTL is the hard maximum any host token may claim.
	MaxAuthorizationTokenTTL = 15 * time.Minute
	// TokenRenewIncrement is the lease extension a renewal asks for. It is capped
	// by MaxAuthorizationTokenTTL, so renewal can never extend past the bound.
	TokenRenewIncrement = 5 * time.Minute
	// BootstrapWrapTTL is how long the one-use wrapping token is valid. It is one
	// delivery window, not a credential lifetime: the host unwraps it once.
	BootstrapWrapTTL = 10 * time.Minute
)

// Reboot-safe login credential. The bootstrap SecretID is deliberately one-use,
// so it cannot be the credential a host logs in with after a reboot. A separate
// rotating SecretID carries a real lifetime and more than one use; the host
// consumes at most one use per boot, and it is replaced before it runs out.
const (
	// LoginSecretIDTTL is the lifetime of a rotating login SecretID.
	LoginSecretIDTTL = 12 * time.Hour
	// LoginSecretIDUses is how many logins one rotating SecretID allows. Two would
	// be the minimum for a single reboot; eight tolerates a short reboot loop
	// before rotation has to catch up.
	LoginSecretIDUses = 8
	// LoginSecretRotationInterval is how often the rotating SecretID is replaced.
	// It is shorter than LoginSecretIDTTL, so rotation always happens before
	// expiry.
	LoginSecretRotationInterval = 6 * time.Hour
	// LoginSecretRotationGrace keeps the previous SecretID usable for a short
	// overlap so a host booting during a rotation still logs in.
	LoginSecretRotationGrace = 30 * time.Minute
)

// hostIDPattern bounds a host identity. Identities are generated by the service
// (`host-0001`), never accepted from a client, and the pattern is what keeps one
// out of a role name, a policy name, or a KV path as anything but a single safe
// segment.
var hostIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,63}$`)

// ValidateHostID enforces the host-identity shape.
func ValidateHostID(hostID string) error {
	if !hostIDPattern.MatchString(hostID) {
		return Invalid("host_id", "must be 3 to 64 characters of [a-z0-9-] starting with a letter")
	}
	return nil
}

// HostRoleName derives the AppRole name from the host identity. It is a pure
// function of the identity: no two distinct host identities produce the same
// name, and no host name, profile, or client input participates.
func HostRoleName(hostID string) (string, error) {
	if err := ValidateHostID(hostID); err != nil {
		return "", err
	}
	return HostRolePrefix + hostID, nil
}

// HostIdentity is the complete, derived identity of one host: its role and the
// KV tree it owns. It carries no credential and no client input. Its policy is
// always FleetHostPolicyName, which is shared and fixed, so it is not a field.
type HostIdentity struct {
	HostID   string
	HostName string
	RoleName string
	// KVPath is the host's own data prefix, `secret/data/hosts/<role name>`.
	KVPath string
}

// NewHostIdentity derives the identity for one host. The host name is validated
// with the same rule the API applies, so a name that reached this point is known
// to be a single safe label.
func NewHostIdentity(hostID, hostName string) (HostIdentity, error) {
	if err := ValidateHostID(hostID); err != nil {
		return HostIdentity{}, err
	}
	if err := ValidateHostName(hostName); err != nil {
		return HostIdentity{}, err
	}
	roleName, err := HostRoleName(hostID)
	if err != nil {
		return HostIdentity{}, err
	}
	return HostIdentity{
		HostID:   hostID,
		HostName: hostName,
		RoleName: roleName,
		KVPath:   HostKVDir(roleName),
	}, nil
}

// HostKVDir is the data prefix of one role's KV tree. It is the one place the
// layout is decided: the segment after `hosts/` is the role name, because that
// is what the fixed policy's template resolves to at login.
func HostKVDir(roleName string) string {
	return HostKVPathPrefix + roleName
}

// MetadataPath is the host's metadata prefix, which a reader needs for listing.
func (h HostIdentity) MetadataPath() string {
	return HostMetadataPathPrefix + h.RoleName
}

// CanaryPath is the approved non-sensitive sentinel secret of this host. It is
// the path the live acceptance check reads.
func (h HostIdentity) CanaryPath() string {
	return h.KVPath + "/canary"
}

// CanaryRef is CanaryPath as a `bao:` reference, which is the form a bundle and a
// policy document use.
func (h HostIdentity) CanaryRef() string {
	return "bao:" + h.CanaryPath()
}

// RoleClaimPath is the non-secret record that binds this host's role name to the
// host. It is created once and read before a role is created, so a role can
// never move to another host.
func (h HostIdentity) RoleClaimPath() (string, error) {
	return RoleClaimPath(h.RoleName)
}

// RoleClaimPath returns the ownership record path for a role name.
func RoleClaimPath(roleName string) (string, error) {
	if !roleNamePattern.MatchString(roleName) {
		return "", Invalid("role_name", "must be a derived fleet role name")
	}
	return RoleClaimPathPrefix + roleName, nil
}

// roleNamePattern is the shape of every name this package derives: the fleet
// prefix plus a validated host identity.
var roleNamePattern = regexp.MustCompile(`^fleet-host-[a-z][a-z0-9-]{2,63}$`)

// roleIDPattern bounds a RoleID as OpenBao issues it (a UUID). The host-side
// credential file is written by a POSIX script without a JSON encoder, so the
// value must never need escaping; anything else is refused before delivery.
var roleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{8,128}$`)

// ValidateRoleID enforces the RoleID shape the bootstrap delivery accepts.
// A value that starts with the role prefix is the role name, which is what the
// delivery carried before the RoleID was read; a login with it always fails.
func ValidateRoleID(roleID string) error {
	if !roleIDPattern.MatchString(roleID) {
		return Invalid("role_id", "must be 8 to 128 characters of [A-Za-z0-9-] as OpenBao issues it")
	}
	if strings.HasPrefix(roleID, HostRolePrefix) {
		return Invalid("role_id", "is the role name, not the RoleID OpenBao issued for it")
	}
	return nil
}

// OwnsPath reports whether a `bao:` reference names this host's own KV tree.
// Anything else — another host's tree, a shared path, a different scheme — is
// not the host's to read.
func (h HostIdentity) OwnsPath(ref string) bool {
	scheme, path, found := strings.Cut(ref, ":")
	if !found || scheme != "bao" {
		return false
	}
	return path == h.KVPath || strings.HasPrefix(path, h.KVPath+"/")
}

// ValidateHostBundle refuses a bundle reference the host does not own. The
// profile renders the per-host path, and this is the second check: a bundle that
// escaped its host prefix would grant another host's secret, so it fails here
// even if a future profile template were wrong.
func (h HostIdentity) ValidateHostBundle(ref string) error {
	if err := ValidateSecretRef(ref); err != nil {
		return fmt.Errorf("host %s: %w", h.HostID, err)
	}
	if !h.OwnsPath(ref) {
		return Invalid("secret_bundles", fmt.Sprintf("%q is outside host %s's own KV path %s", ref, h.HostID, h.KVPath))
	}
	return nil
}

// TokenPolicy is the short-lived, renewable token policy a host role carries.
type TokenPolicy struct {
	TTL            time.Duration
	MaxTTL         time.Duration
	RenewIncrement time.Duration
	Renewable      bool
}

// DefaultTokenPolicy is the policy the adapter configures on every role.
func DefaultTokenPolicy() TokenPolicy {
	return TokenPolicy{
		TTL:            AuthorizationTokenTTL,
		MaxTTL:         MaxAuthorizationTokenTTL,
		RenewIncrement: TokenRenewIncrement,
		Renewable:      true,
	}
}

// Validate enforces that a token is short-lived and renewable: a lifetime above
// zero, a hard maximum at or below 900 seconds, and a max TTL that is not below
// the TTL.
func (p TokenPolicy) Validate() error {
	if !p.Renewable {
		return Invalid("token_policy", "a host token must be renewable so a working job can finish")
	}
	if p.TTL <= 0 {
		return Invalid("token_ttl", "must be greater than zero")
	}
	if p.MaxTTL <= 0 {
		return Invalid("token_max_ttl", "must be greater than zero")
	}
	if p.MaxTTL > MaxAuthorizationTokenTTL {
		return Invalid("token_max_ttl", fmt.Sprintf("%s exceeds the hard maximum of %s", p.MaxTTL, MaxAuthorizationTokenTTL))
	}
	if p.TTL > p.MaxTTL {
		return Invalid("token_ttl", "must not exceed token_max_ttl")
	}
	if p.RenewIncrement <= 0 || p.RenewIncrement > p.MaxTTL {
		return Invalid("token_renew_increment", "must be greater than zero and no greater than the maximum TTL")
	}
	return nil
}

// LoginCredentialPolicy is the reboot-safe rotating SecretID policy. It is
// separate from the one-use bootstrap SecretID on purpose: the bootstrap
// credential is consumed by the first unwrap, and this one is what a host uses on
// every subsequent boot.
type LoginCredentialPolicy struct {
	SecretIDTTL    time.Duration
	SecretIDUses   int
	RotationEvery  time.Duration
	RotationGrace  time.Duration
	RotatesOnLogin bool
}

// DefaultLoginCredentialPolicy is the shipped rotation policy.
func DefaultLoginCredentialPolicy() LoginCredentialPolicy {
	return LoginCredentialPolicy{
		SecretIDTTL:   LoginSecretIDTTL,
		SecretIDUses:  LoginSecretIDUses,
		RotationEvery: LoginSecretRotationInterval,
		RotationGrace: LoginSecretRotationGrace,
	}
}

// Validate enforces a credential that survives a reboot and can be rotated: a
// non-zero lifetime, at least two uses (one to log in, one for the next boot),
// and a rotation interval shorter than the lifetime so rotation is not a race
// with expiry.
func (p LoginCredentialPolicy) Validate() error {
	if p.SecretIDTTL <= 0 {
		return Invalid("login_secret_id_ttl", "must be greater than zero so the credential survives a reboot")
	}
	if p.SecretIDUses < 2 {
		return Invalid("login_secret_id_uses", "must allow at least two logins so a reboot is not the last use")
	}
	if p.RotationEvery <= 0 {
		return Invalid("login_secret_id_rotation", "must be greater than zero")
	}
	if p.RotationEvery >= p.SecretIDTTL {
		return Invalid("login_secret_id_rotation", "must be shorter than the SecretID lifetime")
	}
	if p.RotationGrace < 0 || p.RotationGrace >= p.SecretIDTTL {
		return Invalid("login_secret_id_grace", "must be non-negative and shorter than the SecretID lifetime")
	}
	return nil
}

// RotateAt reports when a credential minted at mintedAt must be replaced, and
// until when the previous one keeps working.
func (p LoginCredentialPolicy) RotateAt(mintedAt time.Time) (rotateAt, previousExpiresAt time.Time) {
	return mintedAt.Add(p.RotationEvery), mintedAt.Add(p.RotationEvery + p.RotationGrace)
}

// SortBundles returns the approved bundle references sorted, so a policy and a
// test see a deterministic list.
func SortBundles(bundles []string) []string {
	out := append([]string(nil), bundles...)
	sort.Strings(out)
	return out
}

// IdentityError is a non-secret identity failure. It deliberately carries no
// credential, no SecretID, and no wrapping token: the role name and the host
// identity are safe to report.
type IdentityError struct {
	Operation string
	HostID    string
	Reason    string
}

func (e *IdentityError) Error() string {
	if e.HostID == "" {
		return fmt.Sprintf("openbao identity: %s: %s", e.Operation, e.Reason)
	}
	return fmt.Sprintf("openbao identity: %s for host %s: %s", e.Operation, e.HostID, e.Reason)
}

// RoleClaimError reports that a role name is already bound to another host. It
// is the refusal a second host gets when it tries to claim an existing role.
type RoleClaimError struct {
	RoleName    string
	ClaimedHost string
	RequestedBy string
}

func (e *RoleClaimError) Error() string {
	return fmt.Sprintf("openbao identity: role %s is already claimed by host %s; host %s cannot reuse it",
		e.RoleName, e.ClaimedHost, e.RequestedBy)
}

// WrapTokenConsumedError reports a second use of a one-use wrapping token. It is
// returned before any network call, so a replay cannot even reach OpenBao.
type WrapTokenConsumedError struct {
	HostID string
}

func (e *WrapTokenConsumedError) Error() string {
	if e.HostID == "" {
		return "openbao identity: wrapping token was already used; a wrapping token is one-use"
	}
	return fmt.Sprintf("openbao identity: wrapping token for host %s was already used; a wrapping token is one-use", e.HostID)
}
