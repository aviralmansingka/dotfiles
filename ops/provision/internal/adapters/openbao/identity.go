package openbao

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type IdentityConfig struct {
	Address   string
	TokenFile string
	Namespace string
	HTTP      HTTPClient
	Timeout   time.Duration
}

type IdentityAdmin struct {
	client *baoClient
}

var _ ports.IdentityBackend = (*IdentityAdmin)(nil)

func NewIdentityAdmin(cfg IdentityConfig) (*IdentityAdmin, error) {
	client, err := newBaoClient(cfg.Address, cfg.Namespace, cfg.HTTP, cfg.Timeout)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.TokenFile) == "" {
		return nil, errors.New("openbao: token file path is required")
	}
	raw, err := os.ReadFile(cfg.TokenFile)
	if err != nil {
		return nil, fmt.Errorf("openbao: read token file: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	clear(raw)
	if token == "" {
		return nil, errors.New("openbao: token file is empty")
	}
	client.token = domain.NewSecret("openbao:management-token", []byte(token))
	return &IdentityAdmin{client: client}, nil
}

func (a *IdentityAdmin) EnsureAppRole(ctx context.Context, role ports.IdentityRole) (ports.IdentityRoleState, error) {
	if role.Name == "" || role.HostID == "" {
		return ports.IdentityRoleState{}, errors.New("openbao: role name and host id are required")
	}
	claimPath, err := domain.RoleClaimPath(role.Name)
	if err != nil {
		return ports.IdentityRoleState{}, err
	}
	claimed, found, err := a.readClaim(ctx, claimPath)
	if err != nil {
		return ports.IdentityRoleState{}, err
	}
	if found && claimed != role.HostID {
		return ports.IdentityRoleState{}, &domain.RoleClaimError{
			RoleName:    role.Name,
			ClaimedHost: claimed,
			RequestedBy: role.HostID,
		}
	}

	policies, exists, err := a.readRolePolicies(ctx, role.Name)
	if err != nil {
		return ports.IdentityRoleState{}, err
	}
	if exists && !(len(policies) == 1 && policies[0] == domain.FleetHostPolicyName) {
		attributed := claimed
		if attributed == "" {
			attributed = "an unknown host"
		}
		return ports.IdentityRoleState{}, &domain.RoleClaimError{
			RoleName:    role.Name,
			ClaimedHost: attributed,
			RequestedBy: role.HostID,
		}
	}

	body := RoleWriteBody(role)
	if err := a.client.write(ctx, http.MethodPost, domain.AppRolePathPrefix+role.Name, body); err != nil {
		return ports.IdentityRoleState{}, fmt.Errorf("openbao: write role %s: %w", role.Name, err)
	}

	if !found {
		claimBody := map[string]any{
			"data":    map[string]any{"host_id": role.HostID, "role_name": role.Name},
			"options": map[string]any{"cas": 0},
		}
		if err := a.client.write(ctx, http.MethodPost, claimPath, claimBody); err != nil {
			current, ok, readErr := a.readClaim(ctx, claimPath)
			if readErr == nil && ok && current == role.HostID {
				return ports.IdentityRoleState{Name: role.Name, HostID: role.HostID, Exists: exists}, nil
			}
			if readErr == nil && ok {
				return ports.IdentityRoleState{}, &domain.RoleClaimError{
					RoleName:    role.Name,
					ClaimedHost: current,
					RequestedBy: role.HostID,
				}
			}
			return ports.IdentityRoleState{}, fmt.Errorf("openbao: claim role %s: %w", role.Name, err)
		}
	}
	return ports.IdentityRoleState{Name: role.Name, HostID: role.HostID, Exists: exists}, nil
}

func RoleWriteBody(role ports.IdentityRole) map[string]any {
	return map[string]any{
		"token_policies":          domain.FleetHostPolicyName,
		"token_ttl":               int64(role.TokenTTL / time.Second),
		"token_max_ttl":           int64(role.TokenMax / time.Second),
		"token_explicit_max_ttl":  int64(role.TokenMax / time.Second),
		"token_no_default_policy": true,
		"bind_secret_id":          true,
		"secret_id_ttl":           int64(role.SecretIDTTL / time.Second),
		"secret_id_num_uses":      role.SecretIDUses,
	}
}

func (a *IdentityAdmin) ReadRoleID(ctx context.Context, roleName string) (string, error) {
	if roleName == "" {
		return "", errors.New("openbao: role name is required")
	}
	var reply struct {
		Data struct {
			RoleID string `json:"role_id"`
		} `json:"data"`
	}
	found, err := a.client.read(ctx, domain.AppRolePathPrefix+roleName+domain.RoleIDPathSuffix, &reply)
	if err != nil {
		return "", fmt.Errorf("openbao: read role id of %s: %w", roleName, err)
	}
	if !found || reply.Data.RoleID == "" {
		return "", fmt.Errorf("openbao: role %s has no role id", roleName)
	}
	return reply.Data.RoleID, nil
}

func (a *IdentityAdmin) MintWrappedSecretID(ctx context.Context, roleName string, spec ports.IdentityWrapSpec) (ports.WrappedSecretID, error) {
	ttl := spec.TTL
	if ttl <= 0 {
		ttl = domain.BootstrapWrapTTL
	}
	wrapped, err := a.client.mintWrapped(ctx, roleName, ttl)
	if err != nil {
		return ports.WrappedSecretID{}, err
	}
	return wrapped, nil
}

func (a *IdentityAdmin) DeleteAppRole(ctx context.Context, roleName string) error {
	if err := a.client.delete(ctx, domain.AppRolePathPrefix+roleName); err != nil {
		return fmt.Errorf("openbao: delete role %s: %w", roleName, err)
	}
	claimPath, err := domain.RoleClaimPath(roleName)
	if err != nil {
		return err
	}
	metadataPath := strings.Replace(claimPath, "secret/data/", "secret/metadata/", 1)
	if err := a.client.delete(ctx, metadataPath); err != nil {
		return fmt.Errorf("openbao: delete role claim %s: %w", roleName, err)
	}
	return nil
}

func (a *IdentityAdmin) ListTokenAccessors(ctx context.Context) ([]string, error) {
	var reply struct {
		Data struct {
			Keys []string `json:"keys"`
		} `json:"data"`
	}
	found, err := a.client.read(ctx, domain.TokenAccessorsPath+"?list=true", &reply)
	if err != nil {
		return nil, fmt.Errorf("openbao: list token accessors: %w", err)
	}
	if !found {
		return nil, nil
	}
	return append([]string(nil), reply.Data.Keys...), nil
}

func (a *IdentityAdmin) LookupTokenAccessor(ctx context.Context, accessor string) (ports.TokenAccessorInfo, bool, error) {
	if strings.TrimSpace(accessor) == "" {
		return ports.TokenAccessorInfo{}, false, errors.New("openbao: token accessor is required")
	}
	var reply struct {
		Data struct {
			Accessor string            `json:"accessor"`
			Policies []string          `json:"policies"`
			Meta     map[string]string `json:"meta"`
		} `json:"data"`
	}
	found, err := a.client.postLookup(ctx, domain.TokenLookupAccessorPath, map[string]any{"accessor": accessor}, &reply)
	if err != nil {
		return ports.TokenAccessorInfo{}, false, fmt.Errorf("openbao: look up token accessor: %w", err)
	}
	if !found {
		return ports.TokenAccessorInfo{}, false, nil
	}
	return ports.TokenAccessorInfo{
		Accessor: firstNonEmptyString(reply.Data.Accessor, accessor),
		Policies: append([]string(nil), reply.Data.Policies...),
		RoleName: reply.Data.Meta["role_name"],
	}, true, nil
}

func (a *IdentityAdmin) RevokeTokenAccessor(ctx context.Context, accessor string) error {
	if strings.TrimSpace(accessor) == "" {
		return errors.New("openbao: token accessor is required")
	}
	if err := a.client.write(ctx, http.MethodPost, domain.TokenRevokeAccessorPath, map[string]any{"accessor": accessor}); err != nil {
		return fmt.Errorf("openbao: revoke token accessor: %w", err)
	}
	return nil
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (c *baoClient) postLookup(ctx context.Context, path string, body, out any) (bool, error) {
	request, err := c.request(ctx, http.MethodPost, path, body)
	if err != nil {
		return false, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return false, fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return false, fmt.Errorf("read body: %w", err)
	}
	if response.StatusCode == http.StatusNotFound ||
		response.StatusCode == http.StatusBadRequest && bytes.Contains(payload, []byte("invalid accessor")) {
		return false, nil
	}
	if response.StatusCode == http.StatusForbidden {
		return false, fmt.Errorf("%w: %s", ports.ErrTokenUnreadable, domain.SanitizeMessage(string(payload)))
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return false, fmt.Errorf("status %d: %s", response.StatusCode, domain.SanitizeMessage(string(payload)))
	}
	if out != nil && len(bytes.TrimSpace(payload)) > 0 {
		if err := json.Unmarshal(payload, out); err != nil {
			return false, fmt.Errorf("response is not JSON: %s", domain.SanitizeMessage(string(payload)))
		}
	}
	return true, nil
}

func (a *IdentityAdmin) readClaim(ctx context.Context, claimPath string) (string, bool, error) {
	var reply struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	found, err := a.client.read(ctx, claimPath, &reply)
	if err != nil {
		return "", false, fmt.Errorf("openbao: read role claim: %w", err)
	}
	if !found {
		return "", false, nil
	}
	hostID, _ := reply.Data.Data["host_id"].(string)
	return hostID, true, nil
}

func (a *IdentityAdmin) readRolePolicies(ctx context.Context, roleName string) ([]string, bool, error) {
	var reply struct {
		Data struct {
			TokenPolicies []string `json:"token_policies"`
			Policies      []string `json:"policies"`
		} `json:"data"`
	}
	found, err := a.client.read(ctx, domain.AppRolePathPrefix+roleName, &reply)
	if err != nil {
		return nil, false, fmt.Errorf("openbao: read role %s: %w", roleName, err)
	}
	if !found {
		return nil, false, nil
	}
	policies := reply.Data.TokenPolicies
	if len(policies) == 0 {
		policies = reply.Data.Policies
	}
	return policies, true, nil
}

type HostIdentityClient struct {
	client *baoClient

	mu       sync.Mutex
	consumed map[string]bool
}

var _ ports.HostSessionClient = (*HostIdentityClient)(nil)

func NewHostIdentityClient(address, namespace string, httpClient HTTPClient, timeout time.Duration) (*HostIdentityClient, error) {
	client, err := newBaoClient(address, namespace, httpClient, timeout)
	if err != nil {
		return nil, err
	}
	return &HostIdentityClient{client: client, consumed: map[string]bool{}}, nil
}

func (h *HostIdentityClient) UnwrapSecretID(ctx context.Context, wrapToken domain.Secret) (domain.Secret, error) {
	value := wrapToken.Bytes()
	defer clear(value)
	if len(value) == 0 {
		return domain.Secret{}, errors.New("openbao: wrapping token is required")
	}
	fingerprint := digest(value)
	h.mu.Lock()
	if h.consumed[fingerprint] {
		h.mu.Unlock()
		return domain.Secret{}, &domain.WrapTokenConsumedError{}
	}
	h.consumed[fingerprint] = true
	h.mu.Unlock()

	var reply struct {
		Data map[string]any `json:"data"`
	}
	request, err := h.client.request(ctx, http.MethodPost, domain.WrappingUnwrapPath, nil)
	if err != nil {
		return domain.Secret{}, fmt.Errorf("openbao: unwrap secret id: %w", err)
	}
	request.Header.Set("X-Vault-Token", string(value))
	if err := h.client.do(request, &reply); err != nil {
		return domain.Secret{}, fmt.Errorf("openbao: unwrap secret id: %w", err)
	}
	secretID, _ := reply.Data["secret_id"].(string)
	if secretID == "" {
		return domain.Secret{}, errors.New("openbao: unwrap returned no secret id")
	}
	return domain.NewSecret("openbao:wrapped-secret-id", []byte(secretID)), nil
}

func (h *HostIdentityClient) Login(ctx context.Context, roleID string, secretID domain.Secret) (ports.HostSession, error) {
	value := secretID.Bytes()
	defer clear(value)
	if roleID == "" || len(value) == 0 {
		return ports.HostSession{}, errors.New("openbao: role id and secret id are required")
	}
	body := map[string]any{"role_id": roleID, "secret_id": string(value)}
	var reply loginReply
	if err := h.client.writeInto(ctx, http.MethodPost, domain.AppRoleLoginPath, body, &reply); err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao: approle login: %w", err)
	}
	return reply.session()
}

func (h *HostIdentityClient) RenewSelf(ctx context.Context, token domain.Secret) (ports.HostSession, error) {
	value := token.Bytes()
	defer clear(value)
	if len(value) == 0 {
		return ports.HostSession{}, errors.New("openbao: session token is required")
	}
	request, err := h.client.request(ctx, http.MethodPost, domain.TokenRenewPath,
		map[string]any{"increment": int64(domain.TokenRenewIncrement / time.Second)})
	if err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao: renew token: %w", err)
	}
	request.Header.Set("X-Vault-Token", string(value))
	var reply loginReply
	if err := h.client.do(request, &reply); err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao: renew token: %w", err)
	}
	return reply.session()
}

func (h *HostIdentityClient) RotateSecretID(ctx context.Context, roleName string, previousAccessor string) (ports.WrappedSecretID, error) {
	wrapped, err := h.client.mintWrapped(ctx, roleName, domain.BootstrapWrapTTL)
	if err != nil {
		return ports.WrappedSecretID{}, err
	}
	if previousAccessor != "" {
		destroy := map[string]any{"secret_id_accessor": previousAccessor}
		if err := h.client.write(ctx, http.MethodPost,
			domain.AppRolePathPrefix+roleName+"/secret-id-accessor/destroy", destroy); err != nil {
			wrapped.WrapToken.Destroy()
			return ports.WrappedSecretID{}, fmt.Errorf("openbao: retire previous secret id accessor: %w", err)
		}
	}
	return wrapped, nil
}

type loginReply struct {
	Auth struct {
		ClientToken   string `json:"client_token"`
		Accessor      string `json:"accessor"`
		LeaseDuration int64  `json:"lease_duration"`
		Renewable     bool   `json:"renewable"`
	} `json:"auth"`
}

func (r loginReply) session() (ports.HostSession, error) {
	if r.Auth.ClientToken == "" {
		return ports.HostSession{}, errors.New("openbao: auth reply carried no client token")
	}
	return ports.HostSession{
		Token:     domain.NewSecret("openbao:session-token", []byte(r.Auth.ClientToken)),
		TTL:       time.Duration(r.Auth.LeaseDuration) * time.Second,
		Renewable: r.Auth.Renewable,
		Accessor:  r.Auth.Accessor,
	}, nil
}

func (c *baoClient) mintWrapped(ctx context.Context, roleName string, ttl time.Duration) (ports.WrappedSecretID, error) {
	if roleName == "" {
		return ports.WrappedSecretID{}, errors.New("openbao: role name is required")
	}
	request, err := c.request(ctx, http.MethodPost, domain.AppRolePathPrefix+roleName+domain.SecretIDPathSuffix, map[string]any{})
	if err != nil {
		return ports.WrappedSecretID{}, fmt.Errorf("openbao: mint secret id: %w", err)
	}
	request.Header.Set("X-Vault-Wrap-TTL", fmt.Sprintf("%d", int64(ttl/time.Second)))
	var reply struct {
		WrapInfo struct {
			Token           string `json:"token"`
			Accessor        string `json:"accessor"`
			WrappedAccessor string `json:"wrapped_accessor"`
			TTL             int64  `json:"ttl"`
		} `json:"wrap_info"`
		Data struct {
			SecretID string `json:"secret_id"`
		} `json:"data"`
	}
	if err := c.do(request, &reply); err != nil {
		return ports.WrappedSecretID{}, fmt.Errorf("openbao: mint secret id for role %s: %w", roleName, err)
	}
	if reply.WrapInfo.Token == "" {
		return ports.WrappedSecretID{}, errors.New("openbao: server did not response-wrap the secret id; refusing an unwrapped credential")
	}
	wrapTTL := time.Duration(reply.WrapInfo.TTL) * time.Second
	if wrapTTL <= 0 {
		wrapTTL = ttl
	}
	accessor := reply.WrapInfo.WrappedAccessor
	if accessor == "" {
		accessor = reply.WrapInfo.Accessor
	}
	return ports.WrappedSecretID{
		WrapToken: domain.NewSecret("openbao:wrapping-token", []byte(reply.WrapInfo.Token)),
		Accessor:  accessor,
		TTL:       wrapTTL,
	}, nil
}

type baoClient struct {
	address   string
	namespace string
	token     domain.Secret
	http      HTTPClient
}

func newBaoClient(address, namespace string, httpClient HTTPClient, timeout time.Duration) (*baoClient, error) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	if address == "" {
		return nil, errors.New("openbao: address is required")
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("openbao: address: %w", err)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopback(parsed.Hostname())) {
		return nil, fmt.Errorf("openbao: address must be https (http is allowed only for loopback), got %q", address)
	}
	if httpClient == nil {
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		httpClient = &http.Client{Timeout: timeout}
	}
	return &baoClient{address: address, namespace: namespace, http: httpClient}, nil
}

func (c *baoClient) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		payload = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.address+"/v1/"+strings.TrimLeft(path, "/"), payload)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.namespace != "" {
		request.Header.Set("X-Vault-Namespace", c.namespace)
	}
	if !c.token.Empty() {
		request.Header.Set("X-Vault-Token", string(c.token.Bytes()))
	}
	return request, nil
}

func (c *baoClient) write(ctx context.Context, method, path string, body any) error {
	return c.writeInto(ctx, method, path, body, nil)
}

func (c *baoClient) writeInto(ctx context.Context, method, path string, body, out any) error {
	request, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	return c.do(request, out)
}

func (c *baoClient) read(ctx context.Context, path string, out any) (bool, error) {
	request, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return false, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return false, fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return false, fmt.Errorf("read body: %w", err)
	}
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("status %d: %s", response.StatusCode, domain.SanitizeMessage(string(payload)))
	}
	if out != nil {
		if err := json.Unmarshal(payload, out); err != nil {
			return false, fmt.Errorf("response is not JSON: %s", domain.SanitizeMessage(string(payload)))
		}
	}
	return true, nil
}

func (c *baoClient) delete(ctx context.Context, path string) error {
	request, err := c.request(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusOK {
		return nil
	}
	return fmt.Errorf("status %d: %s", response.StatusCode, domain.SanitizeMessage(string(payload)))
}

func (c *baoClient) do(request *http.Request, out any) error {
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("status %d: %s", response.StatusCode, domain.SanitizeMessage(string(payload)))
	}
	if out == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("response is not JSON: %s", domain.SanitizeMessage(string(payload)))
	}
	return nil
}

func digest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
