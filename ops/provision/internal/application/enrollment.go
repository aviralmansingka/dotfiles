package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type EnrollmentDeps struct {
	Profiles domain.Catalog
	Devices  ports.DeviceLookup
	Enroller ports.HostEnroller
	Logger   ports.Logger
}

type EnrollmentService struct {
	profiles domain.Catalog
	devices  ports.DeviceLookup
	enroller ports.HostEnroller
	log      ports.Logger
}

func NewEnrollmentService(deps EnrollmentDeps) (*EnrollmentService, error) {
	if deps.Devices == nil {
		return nil, errors.New("application: device lookup is required for enrollment")
	}
	if deps.Enroller == nil {
		return nil, errors.New("application: host enroller is required")
	}
	if deps.Logger == nil {
		return nil, errors.New("application: logger is required")
	}
	return &EnrollmentService{
		profiles: deps.Profiles,
		devices:  deps.Devices,
		enroller: deps.Enroller,
		log:      deps.Logger,
	}, nil
}

var _ ports.HostEnroller = (*EnrollmentService)(nil)

func (s *EnrollmentService) Enroll(ctx context.Context, req ports.EnrollRequest) (ports.EnrollResult, error) {
	profile, ok := s.profiles.Profile(req.Profile)
	if !ok {
		return ports.EnrollResult{}, domain.Invalid("profile", fmt.Sprintf("%q is not an approved profile", req.Profile))
	}
	plan, err := domain.ResolveEnrollment(profile, nil)
	if err != nil {
		return ports.EnrollResult{}, err
	}
	if req.TailnetTag != "" && req.TailnetTag != plan.Tag {
		return ports.EnrollResult{}, domain.Invalid("tailnet_tag",
			"is resolved server-side from the approved profile; a client cannot select a tag")
	}
	if err := req.KeyPolicyOrDefault().Validate(); err != nil {
		return ports.EnrollResult{}, domain.Invalid("auth_key_policy", err.Error())
	}

	device, found, err := s.devices.LookupDevice(ctx, ports.DeviceQuery{HostName: req.Name, Tag: plan.Tag})
	if err != nil {
		return ports.EnrollResult{}, fmt.Errorf("look up tailnet device %q: %w", req.Name, err)
	}
	if found && device.HasTag(plan.Tag) && device.Running() {
		s.log.Info("host.enroll.resumed",
			"host_id", req.HostID,
			"device_id", device.ID,
			"tailnet_tag", plan.Tag,
		)
		return ports.EnrollResult{
			DeviceID:   device.ID,
			TailnetTag: plan.Tag,
			Resumed:    true,
		}, nil
	}
	if found {
		s.log.Warn("host.enroll.device_not_running",
			"host_id", req.HostID,
			"device_id", device.ID,
			"state", device.State,
			"tailnet_tag", plan.Tag,
		)
	}

	result, err := s.enroller.Enroll(ctx, ports.EnrollRequest{
		HostID:         req.HostID,
		Name:           req.Name,
		InstanceID:     req.InstanceID,
		PrivateAddress: req.PrivateAddress,
		Profile:        profile.Name,
		TailnetTag:     plan.Tag,
		KeyPolicy:      plan.KeyPolicy,
		SecretBundles:  append([]string(nil), req.SecretBundles...),
	})
	if err != nil {
		return ports.EnrollResult{}, err
	}
	if result.DeviceID == "" {
		return ports.EnrollResult{}, errors.New("application: enrollment reported no device id")
	}
	result.TailnetTag = plan.Tag
	result.Resumed = false
	s.log.Info("host.enroll.enrolled",
		"host_id", req.HostID,
		"device_id", result.DeviceID,
		"tailnet_tag", plan.Tag,
	)
	return result, nil
}
