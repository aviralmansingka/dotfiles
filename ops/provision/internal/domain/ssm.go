package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	ApprovedEnrollmentParameterPrefix = "/fleet/enroll"
	ApprovedEnrollmentKMSKeyID        = "alias/aws/ssm"
)

var parameterNamePattern = regexp.MustCompile(`^(/[A-Za-z0-9_.-]+)+$`)

const MaxParameterNameLen = 2048

func ValidateParameterName(name string) error {
	switch {
	case name == "":
		return errors.New("parameter name is required")
	case len(name) > MaxParameterNameLen:
		return fmt.Errorf("parameter name is %d characters; the limit is %d", len(name), MaxParameterNameLen)
	case !parameterNamePattern.MatchString(name):
		return fmt.Errorf("parameter name %q must be a hierarchical path of [A-Za-z0-9_.-] segments", name)
	case strings.Contains(name, ".."):
		return fmt.Errorf("parameter name %q must not contain path traversal", name)
	}
	return nil
}
