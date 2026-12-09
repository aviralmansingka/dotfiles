package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	ApprovedRegion = domain.ApprovedAWSRegion

	stateKeyPrefix = "fleet-hosts"
	stateFileName  = "terraform.tfstate"

	defaultBinary  = "terraform"
	defaultTimeout = 30 * time.Minute

	namePrefix         = "fleet-"
	MaxResourceNameLen = 32

	maxDiagnostic = 4096
)

var templateExtensions = []string{".tf", ".tftpl", ".yaml"}

type AWSConfig struct {
	Profiles         domain.Catalog
	Dir              string
	RunDir           string
	SSHPublicKeyFile string
	BootstrapCIDR    string
	StateBucket      string
	StateRegion      string
	VPCID            string
	SubnetID         string
	OwnerTag         string
	TestRunTag       string
	Binary           string
	Timeout          time.Duration
	Runner           CommandRunner
	Locker           KeyedLocker
}

type AWS struct {
	profiles      domain.Catalog
	dir           string
	runDir        string
	sshPublicKey  string
	bootstrapCIDR string
	stateBucket   string
	stateRegion   string
	vpcID         string
	subnetID      string
	ownerTag      string
	testRunTag    string
	binary        string
	timeout       time.Duration
	runner        CommandRunner
	locker        KeyedLocker
}

var _ ports.HostProvider = (*AWS)(nil)

func NewAWS(cfg AWSConfig) (*AWS, error) {
	if len(cfg.Profiles.Profiles()) == 0 {
		return nil, errors.New("terraform: the approved profile catalog is required")
	}
	if err := validateTemplateRoot(cfg.Dir); err != nil {
		return nil, err
	}
	if cfg.RunDir == "" {
		return nil, errors.New("terraform: run directory is required")
	}
	if filepath.Clean(cfg.Dir) == filepath.Clean(cfg.RunDir) {
		return nil, errors.New("terraform: run directory must differ from the template root")
	}
	publicKey, err := readSSHPublicKey(cfg.SSHPublicKeyFile)
	if err != nil {
		return nil, err
	}
	if err := domain.ValidateBootstrapCIDR(cfg.BootstrapCIDR); err != nil {
		return nil, fmt.Errorf("terraform: bootstrap SSH CIDR: %w", err)
	}
	if cfg.StateBucket == "" || cfg.StateRegion == "" {
		return nil, errors.New("terraform: state bucket and state region are required")
	}
	if cfg.VPCID == "" {
		return nil, errors.New("terraform: vpc_id is required: the root creates the host's security group in vpc_id and has no default-VPC fallback")
	}
	if err := domain.ValidateVPCID(cfg.VPCID); err != nil {
		return nil, fmt.Errorf("terraform: %w", err)
	}
	if cfg.SubnetID == "" {
		return nil, errors.New("terraform: subnet_id is required: the root launches the instance in subnet_id and has no default-VPC fallback")
	}
	if err := domain.ValidateSubnetID(cfg.SubnetID); err != nil {
		return nil, fmt.Errorf("terraform: %w", err)
	}
	if err := domain.ValidateTagValue("owner tag", cfg.OwnerTag); err != nil {
		return nil, fmt.Errorf("terraform: %w", err)
	}
	if err := domain.ValidateTagValue("test-run tag", cfg.TestRunTag); err != nil {
		return nil, fmt.Errorf("terraform: %w", err)
	}

	binary := cfg.Binary
	if binary == "" {
		binary = defaultBinary
	}
	if strings.ContainsAny(binary, `/\ `) {
		return nil, fmt.Errorf("terraform: binary %q must be a bare executable name", binary)
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	runner := cfg.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	locker := cfg.Locker
	if locker == nil {
		locker = NewKeyedLocker()
	}

	return &AWS{
		profiles:      cfg.Profiles,
		dir:           cfg.Dir,
		runDir:        cfg.RunDir,
		sshPublicKey:  publicKey,
		bootstrapCIDR: cfg.BootstrapCIDR,
		stateBucket:   cfg.StateBucket,
		stateRegion:   cfg.StateRegion,
		vpcID:         cfg.VPCID,
		subnetID:      cfg.SubnetID,
		ownerTag:      cfg.OwnerTag,
		testRunTag:    cfg.TestRunTag,
		binary:        binary,
		timeout:       timeout,
		runner:        runner,
		locker:        locker,
	}, nil
}

func StateKey(hostName string) string {
	return path.Join(stateKeyPrefix, hostName, stateFileName)
}

func ResourceName(hostName string) string {
	return namePrefix + strings.TrimPrefix(hostName, namePrefix)
}

func (a *AWS) CreateHost(ctx context.Context, req ports.ProviderCreateRequest) (ports.ProviderResource, error) {
	plan, err := a.resolve(req.Name, req.Provider, req.Profile, req.Region, req.Size, req.InstanceType, req.DiskGB, req.Tags)
	if err != nil {
		return ports.ProviderResource{}, err
	}

	unlock := a.locker.Lock(hostLockKey(plan.name), stateLockKey(plan.stateKey))
	defer unlock()

	if err := a.prepare(plan); err != nil {
		return ports.ProviderResource{}, err
	}
	if _, err := a.invoke(ctx, plan, a.initArgs(plan)...); err != nil {
		return ports.ProviderResource{}, err
	}

	existing, recorded, err := a.recorded(ctx, plan)
	if err != nil {
		return ports.ProviderResource{}, err
	}
	if recorded {
		return existing, nil
	}

	if _, err := a.invoke(ctx, plan, a.applyArgs(plan)...); err != nil {
		return ports.ProviderResource{}, err
	}
	created, recorded, err := a.recorded(ctx, plan)
	if err != nil {
		return ports.ProviderResource{}, err
	}
	if !recorded || created.ResourceID == "" {
		return ports.ProviderResource{}, fmt.Errorf("terraform: apply for host %q recorded no instance id", plan.name)
	}
	return created, nil
}

func (a *AWS) StatusHost(ctx context.Context, req ports.ProviderStatusRequest) (ports.ProviderResourceStatus, error) {
	plan, err := a.resolve(req.Name, req.Provider, req.Profile, req.Region, req.Size, "", 0, nil)
	if err != nil {
		return ports.ProviderResourceStatus{}, err
	}

	unlock := a.locker.Lock(hostLockKey(plan.name), stateLockKey(plan.stateKey))
	defer unlock()

	if err := a.prepare(plan); err != nil {
		return ports.ProviderResourceStatus{}, err
	}
	if _, err := a.invoke(ctx, plan, a.initArgs(plan)...); err != nil {
		return ports.ProviderResourceStatus{}, err
	}
	existing, recorded, err := a.recorded(ctx, plan)
	if err != nil {
		return ports.ProviderResourceStatus{}, err
	}
	if !recorded {
		return ports.ProviderResourceStatus{Exists: false}, nil
	}
	if req.ResourceID != "" && existing.ResourceID != req.ResourceID {
		return ports.ProviderResourceStatus{}, fmt.Errorf(
			"terraform: host %q state holds instance %q, not the recorded %q; refusing to report it as this host's resource",
			plan.name, existing.ResourceID, req.ResourceID)
	}
	return ports.ProviderResourceStatus{
		Exists:         true,
		ResourceID:     existing.ResourceID,
		PrivateAddress: existing.PrivateAddress,
	}, nil
}

func (a *AWS) DestroyHost(ctx context.Context, req ports.ProviderDestroyRequest) error {
	plan, err := a.resolve(req.Name, req.Provider, req.Profile, req.Region, req.Size, "", 0, nil)
	if err != nil {
		return err
	}

	unlock := a.locker.Lock(hostLockKey(plan.name), stateLockKey(plan.stateKey))
	defer unlock()

	if err := a.prepare(plan); err != nil {
		return err
	}
	if _, err := a.invoke(ctx, plan, a.initArgs(plan)...); err != nil {
		return err
	}

	existing, recorded, err := a.recorded(ctx, plan)
	if err != nil {
		return err
	}
	if recorded && req.ResourceID != "" && existing.ResourceID != req.ResourceID {
		return fmt.Errorf("terraform: host %q state holds instance %q, not the recorded %q; refusing to destroy",
			plan.name, existing.ResourceID, req.ResourceID)
	}

	if _, err := a.invoke(ctx, plan, a.destroyArgs(plan)...); err != nil {
		return err
	}
	return nil
}

type hostPlan struct {
	name         string
	profile      string
	size         string
	region       string
	instanceType string
	diskGB       int
	ownerTag     string
	vpcID        string
	subnetID     string
	stateKey     string
	workDir      string
}

func (a *AWS) resolve(name string, provider domain.Provider, profileName, region, size, instanceType string, diskGB int, tags map[string]string) (hostPlan, error) {
	if err := domain.ValidateHostName(name); err != nil {
		return hostPlan{}, err
	}
	if provider != domain.ProviderAWS {
		return hostPlan{}, domain.Invalid("provider", fmt.Sprintf("%q is not the approved provider %q", provider, domain.ProviderAWS))
	}
	if err := domain.ValidateAWSRegion(region); err != nil {
		return hostPlan{}, err
	}
	profile, ok := a.profiles.Profile(profileName)
	if !ok {
		return hostPlan{}, domain.Invalid("profile", fmt.Sprintf("%q is not an approved profile", profileName))
	}
	if profile.Provider != domain.ProviderAWS {
		return hostPlan{}, domain.Invalid("profile", fmt.Sprintf("profile %q is not an AWS profile", profileName))
	}
	if !containsString(profile.Regions, region) {
		return hostPlan{}, domain.Invalid("region", fmt.Sprintf("%q is not an approved region for profile %q", region, profileName))
	}
	spec, ok := profile.Sizes[size]
	if !ok {
		return hostPlan{}, domain.Invalid("size", fmt.Sprintf("%q is not an approved size for profile %q", size, profileName))
	}
	if instanceType != "" && instanceType != spec.InstanceType {
		return hostPlan{}, domain.Invalid("instance_type", fmt.Sprintf("%q is not the resolved type of size %q", instanceType, size))
	}
	if diskGB != 0 && diskGB != spec.DiskGB {
		return hostPlan{}, domain.Invalid("disk_gb", fmt.Sprintf("%d is not the resolved disk size of size %q", diskGB, size))
	}

	owner := a.ownerTag
	if tag := tags["owner"]; tag != "" {
		owner = tag
	}
	if err := domain.ValidateTagValue("owner tag", owner); err != nil {
		return hostPlan{}, err
	}
	if resourceName := ResourceName(name); len(resourceName) > MaxResourceNameLen {
		return hostPlan{}, domain.Invalid("name", fmt.Sprintf("host name %q derives the AWS object name %q (%d characters); the limit is %d, so use a name of at most 26 characters unless it already starts with %q",
			name, resourceName, len(resourceName), MaxResourceNameLen, namePrefix))
	}

	return hostPlan{
		name:         name,
		profile:      profileName,
		size:         size,
		region:       region,
		instanceType: spec.InstanceType,
		diskGB:       spec.DiskGB,
		ownerTag:     owner,
		vpcID:        a.vpcID,
		subnetID:     a.subnetID,
		stateKey:     StateKey(name),
		workDir:      filepath.Join(a.runDir, name),
	}, nil
}

func (a *AWS) prepare(plan hostPlan) error {
	if err := os.MkdirAll(plan.workDir, 0o700); err != nil {
		return fmt.Errorf("terraform: create run directory for host %q: %w", plan.name, err)
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return fmt.Errorf("terraform: read template root: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !isTemplateFile(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(a.dir, entry.Name()))
		if err != nil {
			return fmt.Errorf("terraform: read template %s: %w", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(plan.workDir, entry.Name()), data, 0o600); err != nil {
			return fmt.Errorf("terraform: write %s for host %q: %w", entry.Name(), plan.name, err)
		}
	}
	return nil
}

func (a *AWS) recorded(ctx context.Context, plan hostPlan) (ports.ProviderResource, bool, error) {
	result, err := a.invoke(ctx, plan, "output", "-json")
	if err != nil {
		return ports.ProviderResource{}, false, nil
	}
	var outputs map[string]stateOutput
	if err := json.Unmarshal([]byte(result.Stdout), &outputs); err != nil {
		return ports.ProviderResource{}, false, fmt.Errorf("terraform: host %q: unreadable state output: %w", plan.name, err)
	}
	id := outputString(outputs, "instance_id")
	if id == "" {
		return ports.ProviderResource{}, false, nil
	}
	return ports.ProviderResource{ResourceID: id, PrivateAddress: outputString(outputs, "private_ip")}, true, nil
}

type stateOutput struct {
	Value json.RawMessage `json:"value"`
}

func outputString(outputs map[string]stateOutput, name string) string {
	entry, ok := outputs[name]
	if !ok {
		return ""
	}
	var value string
	if err := json.Unmarshal(entry.Value, &value); err != nil {
		return ""
	}
	return value
}

func (a *AWS) initArgs(plan hostPlan) []string {
	return []string{
		"init",
		"-input=false",
		"-no-color",
		"-reconfigure",
		"-backend-config=bucket=" + a.stateBucket,
		"-backend-config=key=" + plan.stateKey,
		"-backend-config=region=" + a.stateRegion,
		"-backend-config=encrypt=true",
	}
}

func (a *AWS) varArgs(plan hostPlan) []string {
	return []string{
		"-var", "host_name=" + plan.name,
		"-var", "profile=" + plan.profile,
		"-var", "size_key=" + plan.size,
		"-var", "instance_type=" + plan.instanceType,
		"-var", "disk_gb=" + strconv.Itoa(plan.diskGB),
		"-var", "vpc_id=" + plan.vpcID,
		"-var", "subnet_id=" + plan.subnetID,
		"-var", "owner=" + plan.ownerTag,
		"-var", "test_run=" + a.testRunTag,
		"-var", "bootstrap_ssh_cidr=" + a.bootstrapCIDR,
		"-var", "ssh_public_key=" + a.sshPublicKey,
	}
}

func (a *AWS) applyArgs(plan hostPlan) []string {
	return append([]string{"apply", "-input=false", "-auto-approve", "-no-color"}, a.varArgs(plan)...)
}

func (a *AWS) destroyArgs(plan hostPlan) []string {
	return append([]string{"destroy", "-input=false", "-auto-approve", "-no-color"}, a.varArgs(plan)...)
}

func (a *AWS) invoke(ctx context.Context, plan hostPlan, args ...string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	result, err := a.runner.Run(ctx, Command{
		Dir:  plan.workDir,
		Name: a.binary,
		Args: args,
		Env:  a.env(),
	})
	if err != nil {
		return result, &InvocationError{Step: args[0], Host: plan.name, Stderr: truncate(result.Stderr), Err: err}
	}
	return result, nil
}

func (a *AWS) env() []string {
	return []string{
		"TF_IN_AUTOMATION=1",
		"TF_INPUT=0",
		"CHECKPOINT_DISABLE=1",
		"AWS_DEFAULT_REGION=" + ApprovedRegion,
	}
}

type InvocationError struct {
	Step   string
	Host   string
	Stderr string
	Err    error
}

func (e *InvocationError) Error() string {
	message := fmt.Sprintf("terraform %s failed for host %q", e.Step, e.Host)
	if e.Stderr != "" {
		message += ": " + e.Stderr
	}
	return message
}

func (e *InvocationError) Unwrap() error { return e.Err }

func hostLockKey(name string) string { return "host:" + name }
func stateLockKey(key string) string { return "state:" + key }
func containsString(vs []string, want string) bool {
	for _, v := range vs {
		if v == want {
			return true
		}
	}
	return false
}

func validateTemplateRoot(dir string) error {
	if dir == "" {
		return errors.New("terraform: template root is required")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("terraform: read template root: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".tf") {
			return nil
		}
	}
	return fmt.Errorf("terraform: template root %s has no .tf file", dir)
}

func readSSHPublicKey(file string) (string, error) {
	if file == "" {
		return "", errors.New("terraform: SSH public key file is required")
	}
	if !strings.HasSuffix(file, ".pub") {
		return "", fmt.Errorf("terraform: SSH public key file %q must be a .pub file", file)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("terraform: read SSH public key file: %w", err)
	}
	key := strings.TrimSpace(string(raw))
	if err := domain.ValidateSSHPublicKey(key); err != nil {
		return "", fmt.Errorf("terraform: SSH public key file %q: %w", file, err)
	}
	return key, nil
}

func isTemplateFile(name string) bool {
	if strings.HasPrefix(name, ".") {
		return false
	}
	for _, extension := range templateExtensions {
		if strings.HasSuffix(name, extension) {
			return true
		}
	}
	return false
}

func truncate(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= maxDiagnostic {
		return text
	}
	return text[len(text)-maxDiagnostic:]
}
