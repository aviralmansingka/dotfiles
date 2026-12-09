package ssm_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

const (
	shippedMainTF      = "../../../terraform/aws/main.tf"
	shippedVariablesTF = "../../../terraform/aws/variables.tf"
)

func TestInstanceRoleReadsOnlyItsOwnEnrollmentPrefix(t *testing.T) {
	t.Parallel()
	document := readFile(t, shippedMainTF)

	wantResource := "arn:aws:ssm:ap-south-1:${data.aws_caller_identity.current.account_id}:parameter${var.enrollment_parameter_prefix}/${var.host_name}/*"
	if !strings.Contains(document, wantResource) {
		t.Fatalf("main.tf does not scope the instance role to\n  %s", wantResource)
	}

	actions := regexp.MustCompile(`"ssm:[A-Z][A-Za-z]+"`).FindAllString(document, -1)
	if len(actions) == 0 {
		t.Fatal("main.tf grants no ssm action at all")
	}
	for _, action := range actions {
		if action != `"ssm:GetParameter"` {
			t.Fatalf("main.tf grants %s; a host may only read its own parameter", action)
		}
	}

	read := policyStatement(t, document, `"ssm:GetParameter"`)
	if strings.Contains(read, `"*"`) {
		t.Fatalf("the GetParameter statement carries a wildcard resource:\n%s", read)
	}
	for _, forbidden := range []string{
		":parameter/*",
		":parameter${var.enrollment_parameter_prefix}/*",
		`parameter/fleet/enroll/*"`,
	} {
		if strings.Contains(document, forbidden) {
			t.Fatalf("main.tf scopes a parameter grant too broadly: %q", forbidden)
		}
	}

	decrypt := policyStatement(t, document, `"kms:Decrypt"`)
	if !regexp.MustCompile(`(?m)^\s*resources\s*=\s*\[\s*"\*"\s*\]`).MatchString(decrypt) {
		t.Fatalf("the kms:Decrypt statement is not the wildcard resource the via-service condition scopes:\n%s", decrypt)
	}
	if !strings.Contains(decrypt, `variable = "kms:ViaService"`) ||
		!strings.Contains(decrypt, `values   = ["ssm.ap-south-1.amazonaws.com"]`) {
		t.Fatalf("the kms:Decrypt statement does not pin the grant to the SSM service:\n%s", decrypt)
	}
	lists := regexp.MustCompile(`(?m)actions\s+=\s+\[([^\]]*)\]`).FindAllStringSubmatch(document, -1)
	if len(lists) == 0 {
		t.Fatal("main.tf has no action list at all")
	}
	for _, list := range lists {
		for _, action := range regexp.MustCompile(`"[^"]+"`).FindAllString(list[1], -1) {
			if strings.Contains(action, "*") {
				t.Fatalf("main.tf grants the wildcard action %s", action)
			}
			if strings.HasPrefix(action, `"kms:`) && action != `"kms:Decrypt"` {
				t.Fatalf("main.tf grants %s; the only kms action may be Decrypt", action)
			}
		}
	}
	for _, forbidden := range []string{
		`data "aws_kms_alias"`,
		`resource "aws_kms_key"`,
		`resource "aws_kms_alias"`,
		`"kms:CreateKey"`,
		`"kms:CreateAlias"`,
		`"kms:PutKeyPolicy"`,
		"target_key_arn",
	} {
		if strings.Contains(document, forbidden) {
			t.Fatalf("main.tf still depends on fleet-owned key machinery: %q", forbidden)
		}
	}

	for _, alias := range regexp.MustCompile(`alias/[A-Za-z0-9_/-]+`).FindAllString(document, -1) {
		if alias != ssm.DefaultKMSKeyID {
			t.Fatalf("main.tf names the key alias %q; the only key is the aws-managed one", alias)
		}
	}

	if !strings.Contains(document, `resource "aws_iam_role_policy" "host_enroll"`) ||
		!strings.Contains(document, `role     = aws_iam_role.host.id`) {
		t.Fatal("main.tf does not attach the enrollment policy to the host role")
	}
	if !strings.Contains(document, "aws_iam_role_policy.host_enroll,") {
		t.Fatal("the instance does not depend on the enrollment policy")
	}
}

func TestRootPrefixMatchesTheApprovedStorePath(t *testing.T) {
	t.Parallel()
	variables := readFile(t, shippedVariablesTF)
	if !strings.Contains(variables, `variable "enrollment_parameter_prefix"`) {
		t.Fatal("variables.tf declares no enrollment_parameter_prefix")
	}
	if !strings.Contains(variables, `default  = "`+ssm.DefaultParameterPrefix+`"`) {
		t.Fatalf("variables.tf default does not match the approved prefix %q", ssm.DefaultParameterPrefix)
	}
	if ssm.DefaultParameterPrefix != domain.ApprovedEnrollmentParameterPrefix {
		t.Fatalf("the adapter default %q is not the approved %q",
			ssm.DefaultParameterPrefix, domain.ApprovedEnrollmentParameterPrefix)
	}
	if ssm.DefaultKMSKeyID != domain.ApprovedEnrollmentKMSKeyID {
		t.Fatalf("the adapter key %q is not the approved %q", ssm.DefaultKMSKeyID, domain.ApprovedEnrollmentKMSKeyID)
	}
	if ssm.DefaultKMSKeyID != "alias/aws/ssm" {
		t.Fatalf("the approved key %q is not the aws-managed ssm key", domain.ApprovedEnrollmentKMSKeyID)
	}
	if ssm.DefaultRegion != domain.ApprovedAWSRegion {
		t.Fatalf("the adapter region %q is not the approved %q", ssm.DefaultRegion, domain.ApprovedAWSRegion)
	}
}

func TestRootStillHasNoSSHIngressDependency(t *testing.T) {
	t.Parallel()
	variables := readFile(t, shippedVariablesTF)
	if !strings.Contains(variables, "variable \"bootstrap_ssh_cidr\"") {
		t.Fatal("variables.tf no longer declares bootstrap_ssh_cidr")
	}
	if !strings.Contains(variables, "default  = \"\"") {
		t.Fatal("bootstrap_ssh_cidr must stay empty by default: enrollment needs no SSH ingress")
	}
	document := readFile(t, shippedMainTF)
	if !strings.Contains(document, "dynamic \"ingress\"") {
		t.Fatal("the security group no longer conditions its ingress on the approved CIDR")
	}
	if strings.Contains(document, "ssm send-command") || strings.Contains(document, "ssh -i") {
		t.Fatal("main.tf contains an enrollment transport; the transport belongs to the worker")
	}
}

func policyStatement(t *testing.T, document, action string) string {
	t.Helper()
	start := strings.Index(document, `data "aws_iam_policy_document" "host_enroll"`)
	if start < 0 {
		t.Fatal("main.tf has no host_enroll policy document")
	}
	for _, block := range strings.Split(document[start:], "\n  statement {") {
		if strings.Contains(block, action) {
			return block
		}
	}
	t.Fatalf("the host_enroll policy has no statement granting %s", action)
	return ""
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}
