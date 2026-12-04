// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application_test

import (
	"context"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	"github.com/juju/juju/caas"
	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/application/internal"
	"github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/testcharms"
)

func (s *serviceSuite) TestUnitOperationsRejectRefreshAfterSnapshot(c *tc.C) {
	interleaving := &refreshingApplicationState{}
	defer s.setupMocks(c, interleaving).Finish()
	unitlessAppUUID := s.createApplicationWithCharm(c, "unitless", testcharms.CharmRepo().CharmDir("unitless"))
	unitlessCharm, err := interleaving.State.GetApplicationCharmSnapshotByAppName(c.Context(), "unitless")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitlessCharm.ApplicationUUID, tc.Equals, unitlessAppUUID.String())

	pod := application.NewMockApplication(gomock.NewController(c))
	pod.EXPECT().Units().Return([]caas.Unit{{Id: "register-0"}}, nil)
	s.caasProvider.EXPECT().Application("register", caas.DeploymentStateful).Return(pod)

	tests := []struct {
		name          string
		run           func() error
		want          error
		allowUnitless bool
	}{
		{
			name: "set-scale",
			run:  func() error { return s.svc.SetApplicationScale(c.Context(), "set-scale", 1) },
			want: applicationerrors.ApplicationScaleChangeConflict,
		}, {
			name: "change-scale",
			run: func() error {
				_, err := s.svc.ChangeApplicationScale(c.Context(), "change-scale", 1)
				return err
			},
			want: applicationerrors.ApplicationScaleChangeConflict,
		}, {
			name: "set-scaling-state",
			run:  func() error { return s.svc.SetApplicationScalingState(c.Context(), "set-scaling-state", 1, true) },
			want: applicationerrors.ApplicationScaleChangeConflict,
		}, {
			name: "set-scaling-start",
			run: func() error {
				return s.svc.SetApplicationScalingStateWithStart(c.Context(), "set-scaling-start", 1, 1, true)
			},
			want: applicationerrors.ApplicationScaleChangeConflict,
		}, {
			name:          "set-removal-target",
			run:           func() error { return s.svc.SetApplicationScalingState(c.Context(), "set-removal-target", 0, false) },
			want:          applicationerrors.ApplicationScaleChangeConflict,
			allowUnitless: true,
		}, {
			name: "set-removal-start",
			run: func() error {
				return s.svc.SetApplicationScalingStateWithStart(c.Context(), "set-removal-start", 0, 0, false)
			},
			want:          applicationerrors.ApplicationScaleChangeConflict,
			allowUnitless: true,
		}, {
			name: "add-machine-units",
			run: func() error {
				_, _, err := s.svc.AddIAASUnits(c.Context(), "add-machine-units", service.AddIAASUnitArg{})
				return err
			},
			want: applicationerrors.ApplicationUnitChangeConflict,
		}, {
			name: "register",
			run: func() error {
				_, _, err := s.svc.RegisterCAASUnit(c.Context(), application.RegisterCAASUnitParams{
					ApplicationName: "register",
					ProviderID:      "register-0",
				})
				return err
			},
			want: applicationerrors.ApplicationUnitChangeConflict,
		},
	}
	for _, test := range tests {
		appUUID := s.createApplication(c, test.name)
		interleaving.nextCharmUUID = corecharm.ID(unitlessCharm.CharmUUID)
		interleaving.snapshots = 0

		// Commit the refresh after the service reads its snapshot, before it
		// performs the conditional write. The service must not retry it.
		c.Check(test.run(), tc.ErrorIs, test.want, tc.Commentf("%s", test.name))
		c.Check(interleaving.snapshots, tc.Equals, 1)

		snapshot, err := interleaving.State.GetApplicationCharmSnapshotByAppName(c.Context(), test.name)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(snapshot, tc.DeepEquals, internal.ApplicationCharmSnapshot{
			ApplicationUUID: appUUID.String(),
			CharmUUID:       unitlessCharm.CharmUUID,
			Unitless:        true,
		})
		scale, err := s.svc.GetApplicationScale(c.Context(), test.name)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(scale, tc.Equals, 0)
		scalingState, err := s.svc.GetApplicationScalingState(c.Context(), test.name)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(scalingState, tc.Equals, service.ScalingState{})
		units, err := s.svc.GetUnitNamesForApplication(c.Context(), test.name)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(units, tc.HasLen, 0)

		// A later request observes the replacement charm and applies the
		// unitless business rule in the service, before any mutation.
		if test.allowUnitless {
			c.Check(test.run(), tc.ErrorIsNil)
		} else {
			c.Check(test.run(), tc.ErrorIs, applicationerrors.UnitlessApplicationCannotHaveUnits)
		}
	}
}

func (s *serviceSuite) TestScaleRejectsRegularRefreshAfterSnapshot(c *tc.C) {
	interleaving := &refreshingApplicationState{}
	defer s.setupMocks(c, interleaving).Finish()
	s.createApplication(c, "foo")
	s.createApplication(c, "other")
	otherCharm, err := interleaving.State.GetApplicationCharmSnapshotByAppName(c.Context(), "other")
	c.Assert(err, tc.ErrorIsNil)
	interleaving.nextCharmUUID = corecharm.ID(otherCharm.CharmUUID)

	err = s.svc.SetApplicationScale(c.Context(), "foo", 2)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationScaleChangeConflict)
	c.Check(interleaving.snapshots, tc.Equals, 1)
	scale, err := s.svc.GetApplicationScale(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(scale, tc.Equals, 0)
}

func (s *serviceSuite) TestScaleAfterRefreshFromUnitless(c *tc.C) {
	interleaving := &refreshingApplicationState{}
	defer s.setupMocks(c, interleaving).Finish()
	appUUID := s.createApplicationWithCharm(c, "unitless", testcharms.CharmRepo().CharmDir("unitless"))
	s.createApplication(c, "regular")
	regularCharm, err := interleaving.State.GetApplicationCharmSnapshotByAppName(c.Context(), "regular")
	c.Assert(err, tc.ErrorIsNil)

	err = interleaving.State.SetApplicationCharm(c.Context(), appUUID, corecharm.ID(regularCharm.CharmUUID), application.SetCharmStateParams{})
	c.Assert(err, tc.ErrorIsNil)
	err = s.svc.SetApplicationScale(c.Context(), "unitless", 2)
	c.Assert(err, tc.ErrorIsNil)
	scale, err := s.svc.GetApplicationScale(c.Context(), "unitless")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(scale, tc.Equals, 2)
}

// refreshingApplicationState deterministically commits a refresh immediately
// after reading the snapshot that a service operation is about to validate.
type refreshingApplicationState struct {
	service.State
	nextCharmUUID corecharm.ID
	snapshots     int
}

func (st *refreshingApplicationState) GetApplicationCharmSnapshotByAppName(ctx context.Context, appName string) (internal.ApplicationCharmSnapshot, error) {
	st.snapshots++
	snapshot, err := st.State.GetApplicationCharmSnapshotByAppName(ctx, appName)
	if err != nil || st.nextCharmUUID == "" {
		return snapshot, err
	}
	err = st.State.SetApplicationCharm(ctx, coreapplication.UUID(snapshot.ApplicationUUID), st.nextCharmUUID, application.SetCharmStateParams{})
	st.nextCharmUUID = ""
	return snapshot, err
}
