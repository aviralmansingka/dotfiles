package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

func TestValidateBootstrapCIDRIsOptIn(t *testing.T) {
	t.Parallel()

	valid := []string{
		"",
		"203.0.113.10/32",
		"203.0.113.0/24",
		"10.0.0.0/8",
		"198.51.100.7/32",
		"192.0.2.128/25",
	}
	for _, cidr := range valid {
		cidr := cidr
		t.Run("valid:"+cidr, func(t *testing.T) {
			t.Parallel()
			if err := domain.ValidateBootstrapCIDR(cidr); err != nil {
				t.Fatalf("ValidateBootstrapCIDR(%q) = %v, want nil", cidr, err)
			}
		})
	}

	invalid := []string{
		"0.0.0.0/0",
		"::/0",
		"0.0.0.0/7",
		"10.0.0.0/1",
		"2001:db8::/64",
		"203.0.113.10/33",
		"203.0.113.10",
		"not-a-cidr",
		"203.0.113.0/24 ",
	}
	for _, cidr := range invalid {
		cidr := cidr
		t.Run("invalid:"+cidr, func(t *testing.T) {
			t.Parallel()
			err := domain.ValidateBootstrapCIDR(cidr)
			if err == nil {
				t.Fatalf("ValidateBootstrapCIDR(%q) = nil, want an error", cidr)
			}
			var validation *domain.ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("ValidateBootstrapCIDR(%q) = %T, want *domain.ValidationError", cidr, err)
			}
			if validation.Field != "bootstrap_ssh_cidr" {
				t.Fatalf("ValidateBootstrapCIDR(%q) field = %q, want bootstrap_ssh_cidr", cidr, validation.Field)
			}
			if !strings.Contains(err.Error(), "bootstrap_ssh_cidr") {
				t.Fatalf("ValidateBootstrapCIDR(%q) error = %q, want it to name the field", cidr, err)
			}
		})
	}
}
