package terraform_test

import (
	"strings"
	"testing"
)

func hostEgress(t *testing.T) []string {
	t.Helper()
	group := block(rootTerraform(t)["main.tf"], `resource "aws_security_group" "host"`)
	if group == "" {
		t.Fatal("main.tf declares no aws_security_group.host")
	}
	return blocks(group, "egress {")
}

func TestHostEgressAllowsHTTPAndHTTPSOnly(t *testing.T) {
	t.Parallel()
	egress := hostEgress(t)
	if len(egress) == 0 {
		t.Fatal("the host security group has no egress block; the bootstrap needs outbound")
	}

	ports := map[string]bool{}
	for _, body := range egress {
		from := assignedValue(body, "from_port")
		to := assignedValue(body, "to_port")
		if from == "" || from != to {
			t.Fatalf("an egress block is not one single port (from_port %q, to_port %q): a range widens the grant", from, to)
		}
		if got := assignedValue(body, "protocol"); got != `"tcp"` {
			t.Fatalf("egress on port %s uses protocol %q, want tcp", from, got)
		}
		if got := assignedValue(body, "cidr_blocks"); got != `["0.0.0.0/0"]` {
			t.Fatalf("egress on port %s is %q, want the public IPv4 range only", from, got)
		}
		if got := assignedValue(body, "ipv6_cidr_blocks"); got != "" {
			t.Fatalf("egress on port %s opens IPv6 (%q); the fleet has no IPv6 route", from, got)
		}
		if strings.TrimSpace(assignedValue(body, "description")) == "" {
			t.Fatalf("egress on port %s has no description saying what needs it", from)
		}
		ports[from] = true
	}

	for _, want := range []string{"80", "443"} {
		if !ports[want] {
			t.Fatalf("the host security group has no egress on %s/tcp; ports are %v", want, ports)
		}
	}
	if len(ports) != 2 {
		t.Fatalf("the host security group egresses on ports %v, want exactly 80 and 443", ports)
	}

	var http string
	for _, body := range egress {
		if assignedValue(body, "from_port") == "80" {
			http = body
		}
	}
	if http == "" {
		t.Fatal("no 80/tcp egress block")
	}
	description := strings.ToLower(assignedValue(http, "description"))
	if !strings.Contains(description, "apt") && !strings.Contains(description, "http") {
		t.Fatalf("the 80/tcp egress description does not say why it is open: %q", description)
	}
}

func TestHostEgressOpensNoIngress(t *testing.T) {
	t.Parallel()
	main := rootTerraform(t)["main.tf"]
	group := block(main, `resource "aws_security_group" "host"`)

	if strings.Contains(group, "ingress {") {
		t.Fatal("the host security group has a literal ingress block; ingress is the dynamic opt-in rule only")
	}
	for _, body := range blocks(group, "egress {") {
		for _, open := range []string{"from_port   = 0", "to_port     = 0"} {
			if strings.Contains(body, open) {
				t.Fatalf("an egress block uses an all-port value (%q)", open)
			}
		}
		if strings.Contains(body, `"-1"`) {
			t.Fatal("an egress block allows every protocol")
		}
	}
}
