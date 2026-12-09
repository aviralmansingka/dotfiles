terraform {
  required_version = ">= 1.5.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "5.100.0"
    }
  }

  backend "s3" {}
}

provider "aws" {
  alias  = "ap_south_1"
  region = "ap-south-1"
}

locals {
  tags = {
    ManagedBy        = "terraform"
    owner            = var.owner
    "fleet-test-run" = var.test_run
    "fleet-network"  = "true"
  }
}

resource "aws_vpc" "fleet" {
  provider = aws.ap_south_1

  cidr_block           = "10.99.0.0/16"
  enable_dns_support   = true
  enable_dns_hostnames = true

  tags = merge(local.tags, { Name = "fleet-vpc" })
}

resource "aws_subnet" "public" {
  provider = aws.ap_south_1

  vpc_id                  = aws_vpc.fleet.id
  cidr_block              = "10.99.1.0/24"
  availability_zone       = "ap-south-1a"
  map_public_ip_on_launch = true

  tags = merge(local.tags, { Name = "fleet-public-1a" })
}

resource "aws_internet_gateway" "fleet" {
  provider = aws.ap_south_1

  vpc_id = aws_vpc.fleet.id

  tags = merge(local.tags, { Name = "fleet-igw" })
}

resource "aws_route_table" "public" {
  provider = aws.ap_south_1

  vpc_id = aws_vpc.fleet.id

  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.fleet.id
  }

  tags = merge(local.tags, { Name = "fleet-public-rt" })
}

resource "aws_route_table_association" "public" {
  provider = aws.ap_south_1

  subnet_id      = aws_subnet.public.id
  route_table_id = aws_route_table.public.id
}

output "vpc_id" {
  description = "VPC the fleet hosts' security groups are created in (host root variable vpc_id)"
  value       = aws_vpc.fleet.id
}

output "subnet_id" {
  description = "Subnet the fleet hosts launch in (host root variable subnet_id)"
  value       = aws_subnet.public.id
}

output "vpc_cidr" {
  description = "Dedicated fleet VPC CIDR, for the teardown audit"
  value       = aws_vpc.fleet.cidr_block
}

output "subnet_cidr" {
  description = "Public fleet subnet CIDR and zone, for the teardown audit"
  value       = "${aws_subnet.public.cidr_block} (${aws_subnet.public.availability_zone})"
}

output "region" {
  description = "Region this network lives in"
  value       = "ap-south-1"
}
