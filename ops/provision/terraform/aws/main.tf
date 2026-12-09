locals {
  state_key = "fleet-hosts/${var.host_name}/terraform.tfstate"

  host_label = startswith(var.host_name, "fleet-") ? trimprefix(var.host_name, "fleet-") : var.host_name
  name       = "fleet-${local.host_label}"

  bootstrap_cidrs = var.bootstrap_ssh_cidr == "" ? [] : [var.bootstrap_ssh_cidr]

  tags = {
    Name             = var.host_name
    ManagedBy        = "terraform"
    owner            = var.owner
    "fleet-test-run" = var.test_run
    "fleet-provider" = "aws"
    "fleet-profile"  = var.profile
    "fleet-size"     = var.size_key
    "fleet-state"    = local.state_key
  }
}

data "aws_ami" "ubuntu" {
  provider    = aws.ap_south_1
  most_recent = true
  owners      = ["099720109477"]

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"]
  }

  filter {
    name   = "state"
    values = ["available"]
  }

  filter {
    name   = "architecture"
    values = ["x86_64"]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }
}

resource "aws_key_pair" "host" {
  provider   = aws.ap_south_1
  key_name   = local.name
  public_key = var.ssh_public_key

  tags = local.tags
}

resource "aws_security_group" "host" {
  provider    = aws.ap_south_1
  name        = local.name
  description = "Fleet host ${var.host_name}: no ingress unless an approved bootstrap CIDR is set, HTTPS egress for Nix and SSM"

  vpc_id = var.vpc_id

  dynamic "ingress" {
    for_each = local.bootstrap_cidrs

    content {
      description = "SSH bootstrap from the approved operator CIDR"
      from_port   = 22
      to_port     = 22
      protocol    = "tcp"
      cidr_blocks = [ingress.value]
    }
  }

  egress {
    description = "Nix installer and binary cache, tailscale.com, and the SSM service endpoints (HTTPS)"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    description = "Ubuntu archive over plain HTTP: apt package installs during cloud-init"
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  tags = local.tags
}

data "aws_caller_identity" "current" {
  provider = aws.ap_south_1
}

data "aws_iam_policy_document" "ec2_assume_role" {
  statement {
    effect  = "Allow"
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "host" {
  provider           = aws.ap_south_1
  name               = local.name
  assume_role_policy = data.aws_iam_policy_document.ec2_assume_role.json

  tags = local.tags
}

resource "aws_iam_role_policy_attachment" "host_ssm" {
  provider   = aws.ap_south_1
  role       = aws_iam_role.host.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

data "aws_iam_policy_document" "host_enroll" {
  statement {
    sid    = "ReadThisHostsEnrollmentParameterOnly"
    effect = "Allow"

    actions   = ["ssm:GetParameter"]
    resources = ["arn:aws:ssm:ap-south-1:${data.aws_caller_identity.current.account_id}:parameter${var.enrollment_parameter_prefix}/${var.host_name}/*"]
  }

  statement {
    sid    = "DecryptOnlyThroughSSM"
    effect = "Allow"

    actions   = ["kms:Decrypt"]
    resources = ["*"]

    condition {
      test     = "StringEquals"
      variable = "kms:ViaService"
      values   = ["ssm.ap-south-1.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "host_enroll" {
  provider = aws.ap_south_1
  name     = "${local.name}-enroll"
  role     = aws_iam_role.host.id
  policy   = data.aws_iam_policy_document.host_enroll.json
}

resource "aws_iam_instance_profile" "host" {
  provider = aws.ap_south_1
  name     = local.name
  role     = aws_iam_role.host.name

  tags = local.tags
}

resource "aws_instance" "host" {
  provider = aws.ap_south_1

  ami                    = data.aws_ami.ubuntu.id
  instance_type          = var.instance_type
  key_name               = aws_key_pair.host.key_name
  subnet_id              = var.subnet_id
  vpc_security_group_ids = [aws_security_group.host.id]
  iam_instance_profile   = aws_iam_instance_profile.host.name

  user_data                   = file("${path.module}/cloud-init.yaml")
  user_data_replace_on_change = true

  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
    instance_metadata_tags      = "enabled"
  }

  root_block_device {
    volume_type           = "gp3"
    volume_size           = var.disk_gb
    encrypted             = true
    delete_on_termination = true
  }

  tags = local.tags

  depends_on = [
    aws_iam_role_policy_attachment.host_ssm,
    aws_iam_role_policy.host_enroll,
  ]
}

output "instance_id" {
  description = "EC2 instance id of this host (empty until the instance exists)"
  value       = aws_instance.host.id
}

output "private_ip" {
  description = "Private address of the host, recorded for inventory and the audit trail; enrollment does not dial it"
  value       = aws_instance.host.private_ip
}

output "region" {
  description = "Region every resource in this root lives in"
  value       = "ap-south-1"
}

output "vpc_id" {
  description = "VPC this host joined, echoed for the teardown audit"
  value       = aws_security_group.host.vpc_id
}

output "subnet_id" {
  description = "Subnet this host launched in, echoed for the teardown audit"
  value       = aws_instance.host.subnet_id
}

output "resource_name" {
  description = "The single prefixed name every AWS object of this host carries"
  value       = local.name
}

output "state_key" {
  description = "S3 object key of this host's state; unique per host name"
  value       = local.state_key
}

output "enrollment_parameter_scope" {
  description = "The only SSM parameter path this host's instance role can read"
  value       = "arn:aws:ssm:ap-south-1:${data.aws_caller_identity.current.account_id}:parameter${var.enrollment_parameter_prefix}/${var.host_name}/*"
}

output "enrollment_kms_key_alias" {
  description = "The AWS-managed key every enrollment parameter is encrypted with; the fleet creates no key"
  value       = "alias/aws/ssm"
}

output "security_group_id" {
  description = "Security group of this host, for the teardown audit"
  value       = aws_security_group.host.id
}
