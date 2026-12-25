package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	HostKVPathPrefix        = "secret/data/hosts/"
	HostMetadataPathPrefix  = "secret/metadata/hosts/"
	RoleClaimPathPrefix     = "secret/data/fleet/identity/roles/"
	HostRolePrefix          = "fleet-host-"
	FleetHostPolicyName     = "fleet-host"
	LegacyHostPolicyPrefix  = "fleet-policy-"
	AppRolePathPrefix       = "auth/approle/role/"
	SecretIDPathSuffix      = "/secret-id"
	RoleIDPathSuffix        = "/role-id"
	AppRoleLoginPath        = "auth/approle/login"
	WrappingUnwrapPath      = "sys/wrapping/unwrap"
	TokenRenewPath          = "auth/token/renew-self"
	TokenAccessorsPath      = "auth/token/accessors"
	TokenLookupAccessorPath = "auth/token/lookup-accessor"
	TokenRevokeAccessorPath = "auth/token/revoke-accessor"
)

const (
	AuthorizationTokenTTL    = 10 * time.Minute
	MaxAuthorizationTokenTTL = 15 * time.Minute
	TokenRenewIncrement      = 5 * time.Minute
	BootstrapWrapTTL         = 10 * time.Minute
)

const (
	LoginSecretIDTTL            = 12 * time.Hour
	LoginSecretIDUses           = 0
	LoginSecretRotationInterval = 6 * time.Hour
	LoginSecretRotationGrace    = 30 * time.Minute
)

var hostIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,63}$`)

func ValidateHostID(hostID string) error {
	if !hostIDPattern.MatchString(hostID) {
		return Invalid("host_id", "must be 3 to 64 characters of [a-z0-9-] starting with a letter")
	}
	return nil
}

func HostRoleName(hostID string) (string, error) {
	if err := ValidateHostID(hostID); err != nil {
		return "", err
	}
	return HostRolePrefix + hostID, nil
}

type HostIdentity struct {
	HostID   string
	HostName string
	RoleName string
	KVPath   string
}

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

func HostKVDir(roleName string) string {
	return HostKVPathPrefix + roleName
}

func (h HostIdentity) MetadataPath() string {
	return HostMetadataPathPrefix + h.RoleName
}

func (h HostIdentity) CanaryPath() string {
	return h.KVPath + "/canary"
}

func (h HostIdentity) CanaryRef() string {
	return "bao:" + h.CanaryPath()
}

func (h HostIdentity) RoleClaimPath() (string, error) {
	return RoleClaimPath(h.RoleName)
}

func RoleClaimPath(roleName string) (string, error) {
	if !roleNamePattern.MatchString(roleName) {
		return "", Invalid("role_name", "must be a derived fleet role name")
	}
	return RoleClaimPathPrefix + roleName, nil
}

var roleNamePattern = regexp.MustCompile(`^fleet-host-[a-z][a-z0-9-]{2,63}$`)

var roleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{8,128}$`)

func ValidateRoleID(roleID string) error {
	if !roleIDPattern.MatchString(roleID) {
		return Invalid("role_id", "must be 8 to 128 characters of [A-Za-z0-9-] as OpenBao issues it")
	}
	if strings.HasPrefix(roleID, HostRolePrefix) {
		return Invalid("role_id", "is the role name, not the RoleID OpenBao issued for it")
	}
	return nil
}

func (h HostIdentity) OwnsPath(ref string) bool {
	scheme, path, found := strings.Cut(ref, ":")
	if !found || scheme != "bao" {
		return false
	}
	return path == h.KVPath || strings.HasPrefix(path, h.KVPath+"/")
}

func (h HostIdentity) ValidateHostBundle(ref string) error {
	if err := ValidateSecretRef(ref); err != nil {
		return fmt.Errorf("host %s: %w", h.HostID, err)
	}
	if !h.OwnsPath(ref) {
		return Invalid("secret_bundles", fmt.Sprintf("%q is outside host %s's own KV path %s", ref, h.HostID, h.KVPath))
	}
	return nil
}

type TokenPolicy struct {
	TTL            time.Duration
	MaxTTL         time.Duration
	RenewIncrement time.Duration
	Renewable      bool
}

func DefaultTokenPolicy() TokenPolicy {
	return TokenPolicy{
		TTL:            AuthorizationTokenTTL,
		MaxTTL:         MaxAuthorizationTokenTTL,
		RenewIncrement: TokenRenewIncrement,
		Renewable:      true,
	}
}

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

type LoginCredentialPolicy struct {
	SecretIDTTL    time.Duration
	SecretIDUses   int
	RotationEvery  time.Duration
	RotationGrace  time.Duration
	RotatesOnLogin bool
}

func DefaultLoginCredentialPolicy() LoginCredentialPolicy {
	return LoginCredentialPolicy{
		SecretIDTTL:   LoginSecretIDTTL,
		SecretIDUses:  LoginSecretIDUses,
		RotationEvery: LoginSecretRotationInterval,
		RotationGrace: LoginSecretRotationGrace,
	}
}

func (p LoginCredentialPolicy) Validate() error {
	if p.SecretIDTTL <= 0 {
		return Invalid("login_secret_id_ttl", "must be greater than zero so the credential survives a reboot")
	}
	if p.SecretIDUses != 0 {
		return Invalid("login_secret_id_uses", "must be zero (unlimited): every command run through bao-exec is a login")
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

func (p LoginCredentialPolicy) RotateAt(mintedAt time.Time) (rotateAt, previousExpiresAt time.Time) {
	return mintedAt.Add(p.RotationEvery), mintedAt.Add(p.RotationEvery + p.RotationGrace)
}

func SortBundles(bundles []string) []string {
	out := append([]string(nil), bundles...)
	sort.Strings(out)
	return out
}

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

type RoleClaimError struct {
	RoleName    string
	ClaimedHost string
	RequestedBy string
}

func (e *RoleClaimError) Error() string {
	return fmt.Sprintf("openbao identity: role %s is already claimed by host %s; host %s cannot reuse it",
		e.RoleName, e.ClaimedHost, e.RequestedBy)
}

type WrapTokenConsumedError struct {
	HostID string
}

func (e *WrapTokenConsumedError) Error() string {
	if e.HostID == "" {
		return "openbao identity: wrapping token was already used; a wrapping token is one-use"
	}
	return fmt.Sprintf("openbao identity: wrapping token for host %s was already used; a wrapping token is one-use", e.HostID)
}
