package fakes

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type IdentityBackend struct {
	mu         sync.Mutex
	roles      map[string]ports.IdentityRole
	claims     map[string]string
	tokens     map[string]ports.TokenAccessorInfo
	unreadable map[string]bool
	accessor   int
	mints      []string
	revoked    []string
	err        error
	mintErr    error
	lookupErr  error
	revokeErr  error
	roleIDErr  error
	wrapTok    string
}

func NewIdentityBackend() *IdentityBackend {
	return &IdentityBackend{
		roles:      map[string]ports.IdentityRole{},
		claims:     map[string]string{},
		tokens:     map[string]ports.TokenAccessorInfo{},
		unreadable: map[string]bool{},
	}
}

var _ ports.IdentityBackend = (*IdentityBackend)(nil)

func (b *IdentityBackend) FailWith(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.err = err
}

func (b *IdentityBackend) FailRoleIDReads(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.roleIDErr = err
}

func (b *IdentityBackend) FailMints(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mintErr = err
}

func (b *IdentityBackend) SetWrapToken(value string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wrapTok = value
}

func (b *IdentityBackend) SeedRoleClaim(roleName, hostID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.claims[roleName] = hostID
}

func (b *IdentityBackend) EnsureAppRole(_ context.Context, role ports.IdentityRole) (ports.IdentityRoleState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return ports.IdentityRoleState{}, b.err
	}
	if claimed, ok := b.claims[role.Name]; ok && claimed != role.HostID {
		return ports.IdentityRoleState{}, &domain.RoleClaimError{
			RoleName:    role.Name,
			ClaimedHost: claimed,
			RequestedBy: role.HostID,
		}
	}
	_, exists := b.roles[role.Name]
	b.claims[role.Name] = role.HostID
	b.roles[role.Name] = role
	return ports.IdentityRoleState{Name: role.Name, HostID: role.HostID, Exists: exists}, nil
}

func (b *IdentityBackend) ReadRoleID(_ context.Context, roleName string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return "", b.err
	}
	if b.roleIDErr != nil {
		return "", b.roleIDErr
	}
	if _, ok := b.roles[roleName]; !ok {
		return "", fmt.Errorf("fake openbao: no role %s", roleName)
	}
	return RoleIDFor(roleName), nil
}

func RoleIDFor(roleName string) string {
	var sum uint32 = 2166136261
	for i := 0; i < len(roleName); i++ {
		sum = (sum ^ uint32(roleName[i])) * 16777619
	}
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", sum, len(roleName))
}

func (b *IdentityBackend) MintWrappedSecretID(_ context.Context, roleName string, spec ports.IdentityWrapSpec) (ports.WrappedSecretID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return ports.WrappedSecretID{}, b.err
	}
	if b.mintErr != nil {
		return ports.WrappedSecretID{}, b.mintErr
	}
	b.accessor++
	ttl := spec.TTL
	if ttl <= 0 {
		ttl = domain.BootstrapWrapTTL
	}
	b.mints = append(b.mints, roleName)
	value := b.wrapTok
	if value == "" {
		value = fmt.Sprintf("wrap-token-%s-%04d", roleName, b.accessor)
	}
	return ports.WrappedSecretID{
		WrapToken: domain.NewSecret("fake:wrap-token", []byte(value)),
		Accessor:  fmt.Sprintf("accessor-%04d", b.accessor),
		TTL:       ttl,
	}, nil
}

func (b *IdentityBackend) DeleteAppRole(_ context.Context, roleName string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	delete(b.roles, roleName)
	delete(b.claims, roleName)
	return nil
}

func (b *IdentityBackend) ListTokenAccessors(_ context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return nil, b.err
	}
	if b.lookupErr != nil {
		return nil, b.lookupErr
	}
	accessors := make([]string, 0, len(b.tokens))
	for accessor := range b.tokens {
		accessors = append(accessors, accessor)
	}
	for i := 1; i < len(accessors); i++ {
		for j := i; j > 0 && accessors[j] < accessors[j-1]; j-- {
			accessors[j], accessors[j-1] = accessors[j-1], accessors[j]
		}
	}
	return accessors, nil
}

func (b *IdentityBackend) LookupTokenAccessor(_ context.Context, accessor string) (ports.TokenAccessorInfo, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return ports.TokenAccessorInfo{}, false, b.err
	}
	if b.lookupErr != nil {
		return ports.TokenAccessorInfo{}, false, b.lookupErr
	}
	if b.unreadable[accessor] {
		return ports.TokenAccessorInfo{}, false, ports.ErrTokenUnreadable
	}
	info, ok := b.tokens[accessor]
	return info, ok, nil
}

func (b *IdentityBackend) RevokeTokenAccessor(_ context.Context, accessor string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.revokeErr != nil {
		return b.revokeErr
	}
	if b.err != nil {
		return b.err
	}
	delete(b.tokens, accessor)
	b.revoked = append(b.revoked, accessor)
	return nil
}

func (b *IdentityBackend) IssueToken(roleName string, policies ...string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.accessor++
	accessor := fmt.Sprintf("accessor-%04d", b.accessor)
	b.tokens[accessor] = ports.TokenAccessorInfo{
		Accessor: accessor,
		Policies: append([]string(nil), policies...),
		RoleName: roleName,
	}
	return accessor
}

func (b *IdentityBackend) MakeUnreadable(accessor string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.unreadable[accessor] = true
}

func (b *IdentityBackend) IssueAppRoleToken(roleName string, defaults ...string) string {
	policies := append(append([]string(nil), defaults...), domain.FleetHostPolicyName)
	return b.IssueToken(roleName, policies...)
}

func (b *IdentityBackend) Tokens() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	accessors := make([]string, 0, len(b.tokens))
	for accessor := range b.tokens {
		accessors = append(accessors, accessor)
	}
	return accessors
}

func (b *IdentityBackend) Revoked() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.revoked...)
}

func (b *IdentityBackend) FailRevokes(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.revokeErr = err
}

func (b *IdentityBackend) FailLookups(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lookupErr = err
}

func (b *IdentityBackend) FailListTokenAccessors(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lookupErr = err
}

func (b *IdentityBackend) Role(name string) (ports.IdentityRole, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	role, ok := b.roles[name]
	return role, ok
}

func (b *IdentityBackend) RoleNames() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return sortedKeys(b.roles)
}

func (b *IdentityBackend) Mints() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.mints...)
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

type Bootstrap struct {
	mu         sync.Mutex
	deliveries []ports.BootstrapMaterial
	paths      []string
	err        error
}

func NewBootstrap() *Bootstrap { return &Bootstrap{} }

var _ ports.BootstrapDelivery = (*Bootstrap)(nil)

func (b *Bootstrap) FailWith(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.err = err
}

func (b *Bootstrap) DeliverBootstrap(_ context.Context, material ports.BootstrapMaterial) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return "", b.err
	}
	b.deliveries = append(b.deliveries, material)
	path := fmt.Sprintf("bootstrap/%s/approle-wrap-token", material.HostID)
	b.paths = append(b.paths, path)
	return path, nil
}

func (b *Bootstrap) Deliveries() []ports.BootstrapMaterial {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]ports.BootstrapMaterial(nil), b.deliveries...)
}

func (b *Bootstrap) Paths() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.paths...)
}

type HostSessions struct {
	mu            sync.Mutex
	issued        map[string]string
	consumed      map[string]bool
	loginTTL      time.Duration
	renewTTL      time.Duration
	renewable     bool
	accessors     int
	unwraps       int
	logins        []string
	rotations     []string
	err           error
	unwrapErr     error
	issuesSession int
}

func NewHostSessions() *HostSessions {
	return &HostSessions{
		issued:    map[string]string{},
		consumed:  map[string]bool{},
		loginTTL:  10 * time.Minute,
		renewTTL:  5 * time.Minute,
		renewable: true,
	}
}

var _ ports.HostSessionClient = (*HostSessions)(nil)

func (h *HostSessions) IssueWrapToken(wrapToken string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.issued[wrapToken] = "secret-id-value"
}

func (h *HostSessions) SetLoginTTL(ttl time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loginTTL = ttl
}

func (h *HostSessions) SetRenewTTL(ttl time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.renewTTL = ttl
}

func (h *HostSessions) SetRenewable(renewable bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.renewable = renewable
}

func (h *HostSessions) FailWith(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.err = err
}

func (h *HostSessions) FailUnwrap(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unwrapErr = err
}

func (h *HostSessions) UnwrapSecretID(_ context.Context, wrapToken domain.Secret) (domain.Secret, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return domain.Secret{}, h.err
	}
	if h.unwrapErr != nil {
		return domain.Secret{}, h.unwrapErr
	}
	value := string(wrapToken.Bytes())
	if h.consumed[value] {
		return domain.Secret{}, &domain.WrapTokenConsumedError{}
	}
	secretID, ok := h.issued[value]
	if !ok {
		return domain.Secret{}, fmt.Errorf("fake host sessions: unknown wrapping token")
	}
	h.consumed[value] = true
	h.unwraps++
	return domain.NewSecret("fake:secret-id", []byte(secretID)), nil
}

func (h *HostSessions) Login(_ context.Context, roleID string, secretID domain.Secret) (ports.HostSession, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return ports.HostSession{}, h.err
	}
	if secretID.Empty() {
		return ports.HostSession{}, fmt.Errorf("fake host sessions: login without a secret id")
	}
	h.logins = append(h.logins, roleID)
	h.issuesSession++
	return ports.HostSession{
		Token:     domain.NewSecret("fake:session", []byte(fmt.Sprintf("session-token-%04d", h.issuesSession))),
		TTL:       h.loginTTL,
		Renewable: h.renewable,
		Accessor:  fmt.Sprintf("token-accessor-%04d", h.issuesSession),
	}, nil
}

func (h *HostSessions) RenewSelf(_ context.Context, token domain.Secret) (ports.HostSession, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return ports.HostSession{}, h.err
	}
	if token.Empty() {
		return ports.HostSession{}, fmt.Errorf("fake host sessions: renewal without a token")
	}
	h.issuesSession++
	return ports.HostSession{
		Token:     domain.NewSecret("fake:session", []byte(fmt.Sprintf("session-token-%04d", h.issuesSession))),
		TTL:       h.renewTTL,
		Renewable: h.renewable,
		Accessor:  fmt.Sprintf("token-accessor-%04d", h.issuesSession),
	}, nil
}

func (h *HostSessions) RotateSecretID(_ context.Context, roleName, previousAccessor string) (ports.WrappedSecretID, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return ports.WrappedSecretID{}, h.err
	}
	h.rotations = append(h.rotations, roleName+"|"+previousAccessor)
	h.accessors++
	return ports.WrappedSecretID{
		WrapToken: domain.NewSecret("fake:wrap-token", []byte(fmt.Sprintf("rotate-wrap-%04d", h.accessors))),
		Accessor:  fmt.Sprintf("rotated-accessor-%04d", h.accessors),
		TTL:       domain.BootstrapWrapTTL,
	}, nil
}

func (h *HostSessions) LoginCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.logins)
}

func (h *HostSessions) UnwrapCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.unwraps
}

func (h *HostSessions) Rotations() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.rotations...)
}
