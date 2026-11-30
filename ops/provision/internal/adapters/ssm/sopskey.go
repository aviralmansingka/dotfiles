package ssm

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

// The sops age identity a provisioned host decrypts its profile with. It is one
// fleet-wide identity, delivered to each host at create time over the same
// control-plane channel the enrollment key uses, because a fleet host has no
// operator and no second transport:
//
//   - Handoff through SSM Parameter Store. The identity is written as a
//     SecureString under the host's own parameter prefix, encrypted with the
//     AWS-managed `alias/aws/ssm` key, so nothing new is created for it and one
//     host cannot read another host's parameter (terraform/aws/main.tf scopes the
//     instance role to <prefix>/<host_name>/*).
//   - Delivery through SSM Run Command, addressed by instance id. The command
//     carries the parameter NAME and never the value, so SSM command history
//     holds a path.
//   - Cleanup on both paths: the parameter is deleted whether the host script
//     succeeded or failed, and the private key is never written anywhere else —
//     not the Nix store, not the repository, not a job record.
//
// The file is persistent rather than tmpfs: the profile decrypts at every
// activation, not once at enrollment, so ~/.config/sops/age/keys.txt is the one
// place it lives on the host (0400, the login user).
const (
	// DefaultSopsAgeKeyPath is where the host keeps the identity. It is sops'
	// own default lookup when SOPS_AGE_KEY_FILE is unset, which is the same path
	// nix/modules/remote/default.nix points sops-nix at.
	DefaultSopsAgeKeyPath = "/home/ubuntu/.config/sops/age/keys.txt"

	// DefaultSopsAgeKeyOwner is the login account of a provisioned host: the
	// image default, the same account the deploy activates the profile as.
	DefaultSopsAgeKeyOwner = DefaultDeployAccount

	// sopsAgeKeySegment names the parameter under the host prefix. It is a fixed
	// name, so the host script needs no argument that could be replayed against
	// another host's parameter.
	sopsAgeKeySegment = "sops-age-key"
)

// loginAccountPattern bounds an account name. It is interpolated into the host
// script and passed to chown, so it is a name and nothing else.
var loginAccountPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// SopsKeyConfig is the deliverer's collaborators and non-secret settings. There
// is no key field: the identity is read from the source at call time.
type SopsKeyConfig struct {
	// Runner delivers the host-side program over SSM Run Command.
	Runner ports.SSMRunner
	// Parameters stores and deletes the SecureString that carries the identity.
	Parameters ports.SSMParameterStore
	// Source reads the identity from the secret store. The reference is a
	// `bao:<kv-path>` pointer, never a value.
	Source ports.SecretSource
	// Ref is the fleet identity's reference, for example
	// bao:secret/data/fleet/sops-age-key.
	Ref string
	// ParameterPrefix is the store path the parameter lives under. It must be the
	// same prefix the instance role is scoped to.
	ParameterPrefix string
	// Region is the parameter's region and the host program's read. SSM names are
	// regional, so it is passed explicitly.
	Region string
	// Path and Owner are where the file lands on the host. Defaults are the
	// deploy account's home and the deploy account.
	Path  string
	Owner string
	// Nonce mints the parameter's last path segment. Defaults to 128 random bits.
	Nonce  func() (string, error)
	Logger ports.Logger
}

// SopsKeyDeliverer writes the fleet age identity to one host.
type SopsKeyDeliverer struct {
	cfg SopsKeyConfig
}

// NewSopsKeyDeliverer validates the configuration and builds the deliverer. A
// half-configured deliverer is refused here rather than at the first host.
func NewSopsKeyDeliverer(cfg SopsKeyConfig) (*SopsKeyDeliverer, error) {
	switch {
	case cfg.Runner == nil:
		return nil, errors.New("ssm: sops key needs the run-command transport")
	case cfg.Parameters == nil:
		return nil, errors.New("ssm: sops key needs the parameter store")
	case cfg.Source == nil:
		return nil, errors.New("ssm: sops key needs a secret source")
	case cfg.Logger == nil:
		return nil, errors.New("ssm: sops key needs a logger")
	}
	if err := domain.ValidateSecretRef(cfg.Ref); err != nil {
		return nil, fmt.Errorf("ssm: sops age key reference: %w", err)
	}
	if strings.TrimSpace(cfg.ParameterPrefix) == "" {
		// The caller owns the approved prefix; this guard refuses an empty one,
		// because path.Join would then place the parameter at the store root.
		return nil, errors.New("ssm: sops key needs the enrollment parameter prefix")
	}
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	if err := domain.ValidateAWSRegion(cfg.Region); err != nil {
		return nil, fmt.Errorf("ssm: sops key region: %w", err)
	}
	if cfg.Path == "" {
		cfg.Path = DefaultSopsAgeKeyPath
	}
	if cfg.Owner == "" {
		cfg.Owner = DefaultSopsAgeKeyOwner
	}
	if err := ValidateSopsKeyPath(cfg.Path); err != nil {
		return nil, err
	}
	if !loginAccountPattern.MatchString(cfg.Owner) {
		return nil, fmt.Errorf("ssm: sops key owner %q must be a login account name", cfg.Owner)
	}
	if !strings.HasPrefix(cfg.Path, "/home/"+cfg.Owner+"/") {
		return nil, fmt.Errorf("ssm: sops key path %q must live under /home/%s, the account that reads it",
			cfg.Path, cfg.Owner)
	}
	if cfg.Nonce == nil {
		cfg.Nonce = RandomNonce
	}
	return &SopsKeyDeliverer{cfg: cfg}, nil
}

// ValidateSopsKeyPath enforces the shape of the host path. The rules exist
// because the path is interpolated into a shell program: absolute, no shell
// metacharacters, not the Nix store (world-readable and immutable), and not /run
// (this file outlives the boot; the profile decrypts at every activation).
func ValidateSopsKeyPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("ssm: sops key path is required")
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("ssm: sops key path %q must be absolute", p)
	}
	if strings.ContainsAny(p, "'\"`$ \\\t\r\n;|&<>()") {
		return fmt.Errorf("ssm: sops key path %q must not contain quotes, whitespace, or shell metacharacters", p)
	}
	if strings.Contains(p, "..") {
		return fmt.Errorf("ssm: sops key path %q must not contain path traversal", p)
	}
	if p == "/nix/store" || strings.HasPrefix(p, "/nix/store/") {
		return fmt.Errorf("ssm: sops key path %q must not be in the Nix store", p)
	}
	if p == "/run" || strings.HasPrefix(p, "/run/") {
		return fmt.Errorf("ssm: sops key path %q must not live under /run: the profile decrypts on every activation", p)
	}
	return nil
}

// Deliver writes the fleet identity to one host.
//
// The order is the security property: validate, read the value, store it under the
// host's own prefix, run the host program, and delete the parameter on both paths.
// A failure to deliver is an error, never a warning: a host without the identity
// cannot activate its profile, and a job that reported "ready" without it would be
// the defect this exists to remove.
func (d *SopsKeyDeliverer) Deliver(ctx context.Context, hostID, hostName, instanceID string) error {
	if strings.TrimSpace(hostID) == "" {
		return domain.Invalid("host_id", "is required")
	}
	if err := domain.ValidateHostName(hostName); err != nil {
		return err
	}
	if err := domain.ValidateInstanceID(instanceID); err != nil {
		return err
	}

	key, err := ports.FetchSecretFrom(ctx, d.cfg.Source, d.cfg.Ref)
	if err != nil {
		return fmt.Errorf("ssm: read the fleet sops age key: %w", err)
	}
	defer key.Destroy()

	nonce, err := d.cfg.Nonce()
	if err != nil {
		return fmt.Errorf("ssm: mint the sops key nonce: %w", err)
	}
	if err := validateNonce(nonce); err != nil {
		return err
	}
	parameter := path.Join(d.cfg.ParameterPrefix, hostName, nonce+"-"+sopsAgeKeySegment)

	if err := d.cfg.Parameters.PutSecureParameter(ctx, ports.SecureParameterRequest{
		Name:  parameter,
		Value: key,
	}); err != nil {
		return err
	}

	runErr := d.run(ctx, instanceID, parameter)
	if deleteErr := d.deleteParameter(ctx, parameter); deleteErr != nil {
		if runErr == nil {
			return deleteErr
		}
		d.cfg.Logger.Error("host.sops_key.parameter_cleanup_failed",
			"parameter", parameter,
			"error", domain.SanitizeMessage(deleteErr.Error()),
		)
	}
	if runErr != nil {
		return runErr
	}
	d.cfg.Logger.Info("host.sops_key.delivered",
		"host_id", hostID,
		"path", d.cfg.Path,
		"owner", d.cfg.Owner,
	)
	return nil
}

// run delivers the host program and refuses a reply that belongs to another
// invocation.
func (d *SopsKeyDeliverer) run(ctx context.Context, instanceID, parameter string) error {
	program, err := SopsKeyScript(SopsKeyScriptOptions{
		ParameterName: parameter,
		Region:        d.cfg.Region,
		Path:          d.cfg.Path,
		Owner:         d.cfg.Owner,
	})
	if err != nil {
		return err
	}
	stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	result, err := d.cfg.Runner.RunCommand(stepCtx, ports.SSMRunRequest{
		InstanceID: instanceID,
		// The comment is the correlation token, exactly as enrollment uses it.
		Comment: instanceID,
		Command: program,
	})
	if err != nil {
		return fmt.Errorf("deliver the fleet sops age key over ssm: %w", err)
	}
	if result.InstanceID != instanceID {
		return fmt.Errorf(
			"deliver the fleet sops age key over ssm: reply names instance %q, not %q", result.InstanceID, instanceID)
	}
	if result.Comment != instanceID {
		return fmt.Errorf(
			"deliver the fleet sops age key over ssm: reply correlation comment %q does not match %q",
			result.Comment, instanceID)
	}
	if result.Status != statusSuccess || result.ExitCode != 0 {
		// stderr only, sanitized: the program prints no key, and nothing but the
		// failure reason may reach a job record.
		return fmt.Errorf(
			"deliver the fleet sops age key over ssm: command did not succeed (status %q, exit %d): %s",
			result.Status, result.ExitCode, domain.SanitizeMessage(result.Stderr))
	}
	return nil
}

func (d *SopsKeyDeliverer) deleteParameter(ctx context.Context, parameter string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	return d.cfg.Parameters.DeleteParameter(cleanupCtx, parameter)
}

// SopsKeyScriptOptions is everything the host-side program needs. Every field is
// a server-resolved value: no client input reaches the program.
type SopsKeyScriptOptions struct {
	// ParameterName is the store path the host reads. It is the only thing about
	// the key that reaches SSM command history.
	ParameterName string
	// Region is the parameter's region, passed explicitly: SSM names are regional.
	Region string
	// Path is where the identity is written, and Owner is the account that reads
	// it. The file is mode 0400, owned by Owner.
	Path  string
	Owner string
}

// SopsKeyScript builds the host-side program that one SSM Run Command runs.
//
// No value appears in it and nothing in it can print one: `set +x` disables
// tracing before anything else runs, the value is captured in a shell variable and
// written with one redirect (never an argv entry, never a process environment
// entry, never a line of output), the file is created under `umask 077`, asserted
// 0400 and re-owned to the login account, and the program's only success output is
// the file's mode and size — never its content.
//
// It refuses to overwrite a *different* identity with a file that is already
// present and non-empty and already owned by the login account, because a re-run
// after a partial attempt must not rotate a working key by accident: the operator's
// rotation is `just secrets-rotate`, not a retried job.
func SopsKeyScript(opts SopsKeyScriptOptions) (string, error) {
	if err := ValidateParameterName(opts.ParameterName); err != nil {
		return "", err
	}
	if err := domain.ValidateAWSRegion(opts.Region); err != nil {
		return "", err
	}
	if err := ValidateSopsKeyPath(opts.Path); err != nil {
		return "", err
	}
	if !loginAccountPattern.MatchString(opts.Owner) {
		return "", fmt.Errorf("ssm: sops key owner %q must be a login account name", opts.Owner)
	}

	var b strings.Builder
	b.WriteString("set -eu\n")
	b.WriteString("set +x\n")
	b.WriteString("umask 077\n")
	// The SSM agent runs as root with a minimal environment: snap-installed aws
	// lives in /snap/bin.
	b.WriteString("PATH='/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin'\n")
	b.WriteString("export PATH\n")
	b.WriteString("PARAM='" + opts.ParameterName + "'\n")
	b.WriteString("KEY='" + opts.Path + "'\n")
	b.WriteString("OWNER='" + opts.Owner + "'\n")
	b.WriteString(`
# A re-run keeps the identity the host already has. Rotating a host's key is an
# operator operation (fresh fleet identity, .sops.yaml, updatekeys, deliver), never
# a side effect of a retried job.
if [ -s "$KEY" ]; then
  if [ "$(stat -c '%a %U' "$KEY")" != "400 $OWNER" ]; then
    chown "$OWNER":"$OWNER" "$KEY"
    chmod 400 "$KEY"
  fi
  echo "sops-age-key: identity already present; left in place"
  exit 0
fi
VALUE=$(aws ssm get-parameter --region '` + opts.Region + `' --name "$PARAM" --with-decryption --query Parameter.Value --output text)
if [ -z "$VALUE" ]; then
  echo "sops-age-key: the parameter was empty" >&2
  exit 1
fi
install -d -m 0700 -o "$OWNER" -g "$OWNER" "$(dirname "$KEY")"
printf '%s' "$VALUE" > "$KEY"
unset VALUE
chown "$OWNER":"$OWNER" "$KEY"
chmod 400 "$KEY"
# The contract is proven here, on the host, before the caller is told it worked.
if [ "$(stat -c '%a %U' "$KEY")" != "400 $OWNER" ]; then
  echo "sops-age-key: the identity file is not 400 $OWNER after delivery" >&2
  exit 1
fi
if ! head -n 1 "$KEY" | grep -q '^# public key: age1'; then
  echo "sops-age-key: the delivered value is not an age identity" >&2
  exit 1
fi
echo "sops-age-key: identity written (400 $OWNER)"
`)
	return b.String(), nil
}
