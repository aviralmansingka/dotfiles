package ssm

import (
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

import ()

const (
	DefaultParameterPrefix = domain.ApprovedEnrollmentParameterPrefix

	DefaultKMSKeyID = domain.ApprovedEnrollmentKMSKeyID

	DefaultRegion = domain.ApprovedAWSRegion

	DefaultHostKeyPath = "/run/fleet-enroll.key"

	DefaultBinary = "aws"

	runShellScriptDocument = "AWS-RunShellScript"

	statusSuccess = "Success"
)
