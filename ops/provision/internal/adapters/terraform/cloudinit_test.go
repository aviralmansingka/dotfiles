package terraform_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const shippedCloudInit = "../../../terraform/aws/cloud-init.yaml"

func TestShippedCloudInitInstallsTailscaledAndHoldsNoSecret(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Clean(shippedCloudInit))
	if err != nil {
		t.Fatalf("read cloud-init: %v", err)
	}
	document := string(raw)

	for _, required := range []string{
		"tailscale.com/install.sh",
		"systemctl enable tailscaled",
		"systemctl start tailscaled",
		"snap install aws-cli --classic",
	} {
		if !strings.Contains(document, required) {
			t.Fatalf("cloud-init is missing %q", required)
		}
	}

	for _, forbidden := range []string{
		"tskey-",
		"--auth-key",
		"fleet-enroll.key",
		"get-parameter",
		"OPENSSH PRIVATE KEY",
		"client_secret",
		"client-secret",
		"tag:aws-host",
		"Authorization:",
	} {
		if strings.Contains(document, forbidden) {
			t.Fatalf("cloud-init must not contain %q", forbidden)
		}
	}
	if strings.Contains(document, "home-manager") || strings.Contains(document, "homeConfigurations") {
		t.Fatal("the tailscaled install must be a system step, not a Home Manager fragment")
	}
}

func TestShippedCloudInitIsTheOnlyUserDataPath(t *testing.T) {
	t.Parallel()
	mainTF, err := os.ReadFile(filepath.Clean("../../../terraform/aws/main.tf"))
	if err != nil {
		t.Fatalf("read main.tf: %v", err)
	}
	if !strings.Contains(string(mainTF), `user_data                   = file("${path.module}/cloud-init.yaml")`) {
		t.Fatal("main.tf must read cloud-init.yaml as user_data")
	}
}
