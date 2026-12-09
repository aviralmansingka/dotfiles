package ssm

import (
	"fmt"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type ScriptOptions struct {
	ParameterName string
	Nonce         string
	Region        string
	HostKeyPath   string
	HostName      string
	Tag           string
}

func Script(opts ScriptOptions) (string, error) {
	if err := ValidateParameterName(opts.ParameterName); err != nil {
		return "", err
	}
	if err := validateNonce(opts.Nonce); err != nil {
		return "", err
	}
	if err := domain.ValidateAWSRegion(opts.Region); err != nil {
		return "", err
	}
	if err := domain.ValidateHostName(opts.HostName); err != nil {
		return "", err
	}
	if err := domain.ValidateTailnetTag(opts.Tag); err != nil {
		return "", err
	}
	if !domain.IsApprovedTailnetTag(opts.Tag) {
		return "", domain.Invalid("tailnet_tag",
			fmt.Sprintf("%q is not the approved tag %q", opts.Tag, domain.ApprovedTailnetTag))
	}
	if !strings.HasPrefix(opts.HostKeyPath, "/run/") {
		return "", fmt.Errorf("ssm: host key path %q must live under /run", opts.HostKeyPath)
	}
	if strings.ContainsAny(opts.HostKeyPath, "'\"`$ \t") {
		return "", fmt.Errorf("ssm: host key path %q must not contain quotes, whitespace, or shell metacharacters", opts.HostKeyPath)
	}

	var b strings.Builder
	b.WriteString("set -eu\n")
	b.WriteString("set +x\n")
	b.WriteString("umask 077\n")
	b.WriteString("PATH='/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin'\n")
	b.WriteString("export PATH\n")
	b.WriteString("PARAM='" + opts.ParameterName + "'\n")
	b.WriteString("NONCE='" + opts.Nonce + "'\n")
	b.WriteString("KEY='" + opts.HostKeyPath + "'\n")
	b.WriteString(`
cleanup() {
  rm -f "$KEY"
}
trap cleanup 0
trap 'cleanup; exit 1' 1 2 15
case "$PARAM" in
  */"$NONCE") ;;
  *) echo "fleet-enroll: the parameter name does not carry this command's nonce" >&2; exit 1 ;;
esac
mkdir -p "$(dirname "$KEY")"
VALUE=$(aws ssm get-parameter --region '` + opts.Region + `' --name "$PARAM" --with-decryption --query Parameter.Value --output text)
printf '%s' "$VALUE" > "$KEY"
unset VALUE
chmod 600 "$KEY"
tailscale up --auth-key="file:$KEY" --advertise-tags='` + opts.Tag + `' --hostname='` + opts.HostName + `' --accept-routes=false
rm -f "$KEY"
trap - 0 1 2 15
if [ -e "$KEY" ]; then
  echo "fleet-enroll: the enrollment key file is still present after the join" >&2
  exit 1
fi
tailscale status --json
`)
	return b.String(), nil
}
