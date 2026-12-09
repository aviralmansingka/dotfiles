package domain

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

const ApprovedAWSRegion = "ap-south-1"

func ValidateAWSRegion(region string) error {
	if region != ApprovedAWSRegion {
		return Invalid("region", fmt.Sprintf("%q is not the approved region %q", region, ApprovedAWSRegion))
	}
	return nil
}

var (
	vpcIDPattern    = regexp.MustCompile(`^vpc-[0-9a-f]{8,17}$`)
	subnetIDPattern = regexp.MustCompile(`^subnet-[0-9a-f]{8,17}$`)
)

func ValidateVPCID(id string) error {
	if strings.TrimSpace(id) == "" {
		return Invalid("vpc_id", "is required; the AWS root creates the security group in vpc_id and has no default-VPC fallback")
	}
	if !vpcIDPattern.MatchString(id) {
		return Invalid("vpc_id", fmt.Sprintf("%q is not a VPC id such as vpc-0123456789abcdef0", id))
	}
	return nil
}

func ValidateSubnetID(id string) error {
	if strings.TrimSpace(id) == "" {
		return Invalid("subnet_id", "is required; the AWS root launches the instance in subnet_id and has no default-VPC fallback")
	}
	if !subnetIDPattern.MatchString(id) {
		return Invalid("subnet_id", fmt.Sprintf("%q is not a subnet id such as subnet-0123456789abcdef0", id))
	}
	return nil
}

var sshPublicKeyPrefixes = []string{
	"ssh-ed25519 ",
	"ssh-rsa ",
	"ecdsa-sha2-nistp256 ",
	"ecdsa-sha2-nistp384 ",
	"ecdsa-sha2-nistp521 ",
	"sk-ssh-ed25519@openssh.com ",
	"sk-ecdsa-sha2-nistp256@openssh.com ",
}

var sshKeyBodyPattern = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

func ValidateSSHPublicKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return Invalid("ssh_public_key", "public key material is required")
	}
	if strings.Contains(key, "PRIVATE KEY") {
		return Invalid("ssh_public_key", "private key material is refused; supply the .pub file")
	}
	if strings.ContainsAny(key, "\r\n") {
		return Invalid("ssh_public_key", "must be a single line of public key material")
	}
	prefix := ""
	for _, candidate := range sshPublicKeyPrefixes {
		if strings.HasPrefix(key, candidate) {
			prefix = candidate
			break
		}
	}
	if prefix == "" {
		return Invalid("ssh_public_key", "must be an OpenSSH public key (ssh-ed25519, ssh-rsa, ecdsa-sha2-nistp*, or a security-key type)")
	}
	fields := strings.SplitN(strings.TrimPrefix(key, prefix), " ", 2)
	if !sshKeyBodyPattern.MatchString(fields[0]) {
		return Invalid("ssh_public_key", "key body is not base64 public key material")
	}
	return nil
}

func ValidateBootstrapCIDR(cidr string) error {
	if cidr == "" {
		return nil
	}
	if cidr == "0.0.0.0/0" || cidr == "::/0" {
		return Invalid("bootstrap_ssh_cidr", fmt.Sprintf("%q is a wildcard; the bootstrap source must be one approved network or empty for no SSH ingress", cidr))
	}
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		return Invalid("bootstrap_ssh_cidr", fmt.Sprintf("%q is not an IP network in CIDR form", cidr))
	}
	ones, bits := network.Mask.Size()
	if bits != 32 {
		return Invalid("bootstrap_ssh_cidr", fmt.Sprintf("%q is not an IPv4 network", cidr))
	}
	if ones < 8 {
		return Invalid("bootstrap_ssh_cidr", fmt.Sprintf("%q is wider than /8; 0.0.0.0/0 is never an approved bootstrap source", cidr))
	}
	return nil
}

var tagValuePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{1,63}$`)

func ValidateTagValue(field, value string) error {
	if !tagValuePattern.MatchString(value) {
		return Invalid(field, "must be 2 to 64 characters of [A-Za-z0-9._:-] and start alphanumeric")
	}
	return nil
}
