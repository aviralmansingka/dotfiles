package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type Service struct {
	API          API                 `yaml:"api"`
	Temporal     Temporal            `yaml:"temporal"`
	Storage      Storage             `yaml:"storage"`
	Tokens       Tokens              `yaml:"tokens"`
	ProfilesFile string              `yaml:"profiles_file"`
	Limits       Limits              `yaml:"limits"`
	Providers    map[string]Provider `yaml:"providers"`
	Enrollment   Enrollment          `yaml:"enrollment"`
	OpenBao      OpenBaoIdentity     `yaml:"openbao"`
	Logging      Logging             `yaml:"logging"`
}

type Enrollment struct {
	Tailscale TailscaleEnrollment `yaml:"tailscale"`
	OpenBao   OpenBaoEnrollment   `yaml:"openbao"`
	SSM       SSMEnrollment       `yaml:"ssm"`
}

type TailscaleEnrollment struct {
	BaseURL        string `yaml:"base_url"`
	Tailnet        string `yaml:"tailnet"`
	OAuthClientID  string `yaml:"oauth_client_id"`
	OAuthSecretRef string `yaml:"oauth_secret_ref"`
}

type OpenBaoEnrollment struct {
	Address   string `yaml:"address"`
	TokenFile string `yaml:"token_file"`
	Namespace string `yaml:"namespace"`
}

type SSMEnrollment struct {
	Region                  string `yaml:"region"`
	ParameterPrefix         string `yaml:"parameter_prefix"`
	HostKeyPath             string `yaml:"host_key_path"`
	Binary                  string `yaml:"binary"`
	AgentTimeoutSeconds     int    `yaml:"agent_timeout_seconds"`
	BootstrapTimeoutSeconds int    `yaml:"bootstrap_timeout_seconds"`
	KeyDeliveryRetrySeconds int    `yaml:"key_delivery_retry_seconds"`
	CommandTimeoutSeconds   int    `yaml:"command_timeout_seconds"`
	PollIntervalSeconds     int    `yaml:"poll_interval_seconds"`
}

func (e Enrollment) Configured() bool {
	return e.Tailscale.OAuthSecretRef != "" && e.OpenBao.TokenFile != "" && e.SSM.ParameterPrefix != ""
}

func (e Enrollment) Validate() error {
	if e.Tailscale.OAuthSecretRef == "" && e.OpenBao.TokenFile == "" && e.SSM.ParameterPrefix == "" {
		return nil
	}
	if e.Tailscale.OAuthSecretRef == "" {
		return errors.New("enrollment.tailscale.oauth_secret_ref is required")
	}
	if err := domain.ValidateSecretRef(e.Tailscale.OAuthSecretRef); err != nil {
		return fmt.Errorf("enrollment.tailscale.oauth_secret_ref: %w", err)
	}
	if e.Tailscale.OAuthClientID == "" {
		return errors.New("enrollment.tailscale.oauth_client_id is required")
	}
	if e.OpenBao.TokenFile == "" {
		return errors.New("enrollment.openbao.token_file is required")
	}
	if strings.ContainsAny(e.OpenBao.TokenFile, " \t") {
		return errors.New("enrollment.openbao.token_file must not contain whitespace")
	}
	if e.SSM.Region == "" {
		return errors.New("enrollment.ssm.region is required")
	}
	if err := domain.ValidateAWSRegion(e.SSM.Region); err != nil {
		return fmt.Errorf("enrollment.ssm.region: %w", err)
	}
	if e.SSM.ParameterPrefix == "" {
		return errors.New("enrollment.ssm.parameter_prefix is required: the instance role is scoped to <prefix>/<host_name>/*")
	}
	if err := domain.ValidateParameterName(e.SSM.ParameterPrefix); err != nil {
		return fmt.Errorf("enrollment.ssm.parameter_prefix: %w", err)
	}
	if e.SSM.ParameterPrefix != domain.ApprovedEnrollmentParameterPrefix {
		return fmt.Errorf("enrollment.ssm.parameter_prefix must be the approved %q: terraform/aws/main.tf scopes the instance role to exactly that path",
			domain.ApprovedEnrollmentParameterPrefix)
	}
	if e.SSM.HostKeyPath == "" {
		return errors.New("enrollment.ssm.host_key_path is required: the key file is created on the host and removed after the join")
	}
	if !strings.HasPrefix(e.SSM.HostKeyPath, "/run/") {
		return errors.New("enrollment.ssm.host_key_path must live under /run, so a reboot removes it")
	}
	if e.SSM.Binary != "" && strings.ContainsAny(e.SSM.Binary, "/\\ \t") {
		return fmt.Errorf("enrollment.ssm.binary %q must be a bare executable name", e.SSM.Binary)
	}
	if e.SSM.AgentTimeoutSeconds < 0 || e.SSM.AgentTimeoutSeconds > 3600 {
		return errors.New("enrollment.ssm.agent_timeout_seconds must be between 0 and 3600")
	}
	if e.SSM.BootstrapTimeoutSeconds < 0 || e.SSM.BootstrapTimeoutSeconds > 3600 {
		return errors.New("enrollment.ssm.bootstrap_timeout_seconds must be between 0 and 3600")
	}
	if e.SSM.KeyDeliveryRetrySeconds < 0 || e.SSM.KeyDeliveryRetrySeconds > 3600 {
		return errors.New("enrollment.ssm.key_delivery_retry_seconds must be between 0 and 3600")
	}
	if e.SSM.CommandTimeoutSeconds < 0 || e.SSM.CommandTimeoutSeconds > 86400 {
		return errors.New("enrollment.ssm.command_timeout_seconds must be between 0 and 86400")
	}
	if e.SSM.PollIntervalSeconds < 0 || e.SSM.PollIntervalSeconds > 300 {
		return errors.New("enrollment.ssm.poll_interval_seconds must be between 0 and 300")
	}
	return nil
}

type OpenBaoIdentity struct {
	Address            string `yaml:"address"`
	TokenFile          string `yaml:"token_file"`
	Namespace          string `yaml:"namespace"`
	BootstrapDir       string `yaml:"bootstrap_dir"`
	TokenTTLSeconds    int    `yaml:"token_ttl_seconds"`
	MaxTokenTTLSeconds int    `yaml:"max_token_ttl_seconds"`
}

func (o OpenBaoIdentity) Configured() bool {
	return o.Address != "" || o.TokenFile != "" || o.BootstrapDir != ""
}

func (o OpenBaoIdentity) TokenTTL() time.Duration {
	seconds := o.TokenTTLSeconds
	if seconds == 0 {
		seconds = int(domain.AuthorizationTokenTTL / time.Second)
	}
	return time.Duration(seconds) * time.Second
}

func (o OpenBaoIdentity) MaxTokenTTL() time.Duration {
	seconds := o.MaxTokenTTLSeconds
	if seconds == 0 {
		seconds = int(domain.MaxAuthorizationTokenTTL / time.Second)
	}
	return time.Duration(seconds) * time.Second
}

func (o OpenBaoIdentity) Validate() error {
	if !o.Configured() {
		return nil
	}
	if o.Address == "" {
		return errors.New("openbao.address is required")
	}
	if o.TokenFile == "" {
		return errors.New("openbao.token_file is required")
	}
	if strings.ContainsAny(o.TokenFile, " \t") {
		return errors.New("openbao.token_file must not contain whitespace")
	}
	if o.BootstrapDir == "" {
		return errors.New("openbao.bootstrap_dir is required: the wrapping token is delivered as a 0600 file, never a payload")
	}
	if !filepath.IsAbs(o.BootstrapDir) {
		return errors.New("openbao.bootstrap_dir must be an absolute path")
	}
	if strings.ContainsAny(o.BootstrapDir, "\t") {
		return errors.New("openbao.bootstrap_dir must not contain whitespace")
	}
	clean := filepath.ToSlash(filepath.Clean(o.BootstrapDir))
	if clean == "/nix/store" || strings.HasPrefix(clean, "/nix/store/") {
		return errors.New("openbao.bootstrap_dir must not be in the Nix store: bootstrap material is written at runtime, mode 0600")
	}
	for _, segment := range strings.Split(clean, "/") {
		switch segment {
		case ".git", ".terraform":
			return errors.New("openbao.bootstrap_dir must not be a Git or Terraform directory: bootstrap material is never a tracked or state file")
		}
	}
	if strings.HasSuffix(clean, ".tfstate") || strings.HasSuffix(clean, ".tfstate.d") {
		return errors.New("openbao.bootstrap_dir must not be Terraform state")
	}
	if o.TokenTTLSeconds < 0 || o.MaxTokenTTLSeconds < 0 {
		return errors.New("openbao token lifetimes must not be negative")
	}
	policy := domain.TokenPolicy{
		TTL:            o.TokenTTL(),
		MaxTTL:         o.MaxTokenTTL(),
		RenewIncrement: domain.TokenRenewIncrement,
		Renewable:      true,
	}
	if err := policy.Validate(); err != nil {
		return fmt.Errorf("openbao: %w", err)
	}
	return nil
}

type API struct {
	Listen           string `yaml:"listen"`
	AllowNonLoopback bool   `yaml:"allow_non_loopback"`
	TLS              TLS    `yaml:"tls"`
}

type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

func (t TLS) Enabled() bool { return t.CertFile != "" && t.KeyFile != "" }

type Temporal struct {
	HostPort  string `yaml:"host_port"`
	Namespace string `yaml:"namespace"`
	TaskQueue string `yaml:"task_queue"`
}

type Storage struct {
	StateFile string `yaml:"state_file"`
}

type Tokens struct {
	File string `yaml:"file"`
}

type Limits struct {
	MaxConcurrentJobs      int `yaml:"max_concurrent_jobs"`
	TerraformStateLocks    int `yaml:"terraform_state_locks"`
	MaxConcurrentProvision int `yaml:"max_concurrent_provisioning"`
}

type Provider struct {
	Region      string      `yaml:"region"`
	Credentials Credentials `yaml:"credentials"`
	Bootstrap   Bootstrap   `yaml:"bootstrap"`
	Terraform   Terraform   `yaml:"terraform"`
}

type Credentials struct {
	Kind        string `yaml:"kind"`
	RoleIDRef   string `yaml:"role_id_ref"`
	SecretIDRef string `yaml:"secret_id_ref"`
}

type Bootstrap struct {
	SSHSourceRef     string `yaml:"ssh_source_ref"`
	SSHSourceCIDR    string `yaml:"ssh_source_cidr"`
	SSHPublicKeyFile string `yaml:"ssh_public_key_file"`
}

type Terraform struct {
	Dir            string `yaml:"dir"`
	RunDir         string `yaml:"run_dir"`
	Binary         string `yaml:"binary"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
	StateBucket    string `yaml:"state_bucket"`
	StateRegion    string `yaml:"state_region"`
	VPCID          string `yaml:"vpc_id"`
	SubnetID       string `yaml:"subnet_id"`
	OwnerTag       string `yaml:"owner_tag"`
	TestRunTag     string `yaml:"test_run_tag"`
}

type Logging struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func LoadService(path string) (*Service, error) {
	if path == "" {
		return nil, errors.New("config: service config path is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var service Service
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&service); err != nil {
		return nil, fmt.Errorf("config: decode %s: %w", path, err)
	}
	if err := service.Validate(); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	return &service, nil
}

func (s *Service) Validate() error {
	if s.API.Listen == "" {
		return errors.New("api.listen is required")
	}
	host, _, err := net.SplitHostPort(s.API.Listen)
	if err != nil {
		return fmt.Errorf("api.listen %q is not host:port: %w", s.API.Listen, err)
	}
	address := net.ParseIP(host)
	loopback := address != nil && address.IsLoopback()
	if !loopback && !s.API.AllowNonLoopback {
		return fmt.Errorf("api.listen %q is not loopback; set api.allow_non_loopback only for a documented exception", s.API.Listen)
	}
	if !loopback && !s.API.TLS.Enabled() {
		return errors.New("api.tls.cert_file and api.tls.key_file are required off loopback")
	}
	if s.API.TLS.CertFile != "" && s.API.TLS.KeyFile == "" || s.API.TLS.KeyFile != "" && s.API.TLS.CertFile == "" {
		return errors.New("api.tls.cert_file and api.tls.key_file must be set together")
	}
	if s.Temporal.HostPort == "" {
		return errors.New("temporal.host_port is required")
	}
	if s.Temporal.Namespace == "" {
		return errors.New("temporal.namespace is required")
	}
	if s.Temporal.TaskQueue == "" {
		return errors.New("temporal.task_queue is required")
	}
	if s.Storage.StateFile == "" {
		return errors.New("storage.state_file is required")
	}
	if s.Tokens.File == "" {
		return errors.New("tokens.file is required")
	}
	if s.ProfilesFile == "" {
		return errors.New("profiles_file is required")
	}
	if s.Limits.MaxConcurrentJobs <= 0 || s.Limits.MaxConcurrentJobs > 64 {
		return errors.New("limits.max_concurrent_jobs must be between 1 and 64")
	}
	if s.Limits.MaxConcurrentProvision <= 0 || s.Limits.MaxConcurrentProvision > 64 {
		return errors.New("limits.max_concurrent_provisioning must be between 1 and 64")
	}
	if s.Limits.TerraformStateLocks <= 0 {
		return errors.New("limits.terraform_state_locks must be at least 1")
	}
	if len(s.Providers) == 0 {
		return errors.New("providers: at least one approved provider is required")
	}
	aws, ok := s.Providers["aws"]
	if !ok {
		return errors.New("providers.aws is required")
	}
	if aws.Region == "" {
		return errors.New("providers.aws.region is required")
	}
	if err := domain.ValidateAWSRegion(aws.Region); err != nil {
		return fmt.Errorf("providers.aws.region: %w", err)
	}
	if aws.Credentials.Kind != "openbao_approle" {
		return errors.New("providers.aws.credentials.kind must be openbao_approle")
	}
	if aws.Credentials.RoleIDRef == "" || aws.Credentials.SecretIDRef == "" {
		return errors.New("providers.aws.credentials.role_id_ref and secret_id_ref are required")
	}
	if err := aws.Bootstrap.Validate(); err != nil {
		return err
	}
	if err := aws.Terraform.Validate(); err != nil {
		return err
	}
	if err := s.Enrollment.Validate(); err != nil {
		return fmt.Errorf("enrollment: %w", err)
	}
	if err := s.OpenBao.Validate(); err != nil {
		return fmt.Errorf("openbao: %w", err)
	}
	switch s.Logging.Format {
	case "", "json", "text":
	default:
		return fmt.Errorf("logging.format %q must be json or text", s.Logging.Format)
	}
	return nil
}

func (b Bootstrap) Validate() error {
	if b.SSHSourceRef == "" {
		return errors.New("providers.aws.bootstrap.ssh_source_ref is required")
	}
	if err := domain.ValidateBootstrapCIDR(b.SSHSourceCIDR); err != nil {
		return fmt.Errorf("providers.aws.bootstrap.ssh_source_cidr: %w", err)
	}
	if b.SSHPublicKeyFile == "" {
		return errors.New("providers.aws.bootstrap.ssh_public_key_file is required")
	}
	if !strings.HasSuffix(b.SSHPublicKeyFile, ".pub") {
		return fmt.Errorf("providers.aws.bootstrap.ssh_public_key_file %q must name a .pub file", b.SSHPublicKeyFile)
	}
	return nil
}

func (t Terraform) Validate() error {
	switch {
	case t.Dir == "":
		return errors.New("providers.aws.terraform.dir is required")
	case t.RunDir == "":
		return errors.New("providers.aws.terraform.run_dir is required")
	case t.StateBucket == "":
		return errors.New("providers.aws.terraform.state_bucket is required")
	case t.StateRegion == "":
		return errors.New("providers.aws.terraform.state_region is required")
	}
	if err := domain.ValidateVPCID(t.VPCID); err != nil {
		return fmt.Errorf("providers.aws.terraform: %w", err)
	}
	if err := domain.ValidateSubnetID(t.SubnetID); err != nil {
		return fmt.Errorf("providers.aws.terraform: %w", err)
	}
	if clean := filepath.Clean(t.Dir); clean == filepath.Clean(t.RunDir) {
		return errors.New("providers.aws.terraform.run_dir must differ from dir; the template root is never written")
	}
	if t.Binary != "" && strings.ContainsAny(t.Binary, "/\\ \t") {
		return fmt.Errorf("providers.aws.terraform.binary %q must be a bare executable name", t.Binary)
	}
	if t.TimeoutSeconds < 0 || t.TimeoutSeconds > 24*60*60 {
		return errors.New("providers.aws.terraform.timeout_seconds must be between 0 and 86400")
	}
	if err := domain.ValidateTagValue("providers.aws.terraform.owner_tag", t.OwnerTag); err != nil {
		return err
	}
	if err := domain.ValidateTagValue("providers.aws.terraform.test_run_tag", t.TestRunTag); err != nil {
		return err
	}
	return nil
}

type profileDocument struct {
	Profiles []profileSpec `yaml:"profiles"`
}

type profileSpec struct {
	Name          string              `yaml:"name"`
	DisplayName   string              `yaml:"display_name"`
	Provider      string              `yaml:"provider"`
	Regions       []string            `yaml:"regions"`
	Sizes         map[string]sizeSpec `yaml:"sizes"`
	Tags          map[string]string   `yaml:"tags"`
	SecretBundles map[string]string   `yaml:"secret_bundles"`
	FlakeRef      string              `yaml:"flake_ref"`
	TailnetTag    string              `yaml:"tailnet_tag"`
}

type sizeSpec struct {
	InstanceType string `yaml:"instance_type"`
	DiskGB       int    `yaml:"disk_gb"`
}

func LoadProfiles(path string) (domain.Catalog, error) {
	if path == "" {
		return domain.Catalog{}, errors.New("config: profiles path is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return domain.Catalog{}, fmt.Errorf("config: read %s: %w", path, err)
	}
	var doc profileDocument
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil {
		return domain.Catalog{}, fmt.Errorf("config: decode %s: %w", path, err)
	}
	profiles := make([]domain.Profile, 0, len(doc.Profiles))
	for _, spec := range doc.Profiles {
		sizes := make(map[string]domain.SizeSpec, len(spec.Sizes))
		for name, size := range spec.Sizes {
			sizes[name] = domain.SizeSpec{Name: name, InstanceType: size.InstanceType, DiskGB: size.DiskGB}
		}
		profiles = append(profiles, domain.Profile{
			Name:          spec.Name,
			DisplayName:   spec.DisplayName,
			Provider:      domain.Provider(spec.Provider),
			Regions:       spec.Regions,
			Sizes:         sizes,
			Tags:          spec.Tags,
			SecretBundles: spec.SecretBundles,
			FlakeRef:      spec.FlakeRef,
			TailnetTag:    spec.TailnetTag,
		})
	}
	catalog, err := domain.NewCatalog(profiles)
	if err != nil {
		return domain.Catalog{}, fmt.Errorf("config: %s: %w", path, err)
	}
	return catalog, nil
}
