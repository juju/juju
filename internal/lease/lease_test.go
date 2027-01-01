// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package lease

import (
	"testing"
	"time"

	gomock "github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/tc"

	"github.com/juju/juju/core/lease"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/uuid"
)

type secretaryFinderSuite struct {
	testhelpers.IsolationSuite

	secretary *MockSecretary
}

func TestSecretaryFinderSuite(t *testing.T) {
	tc.Run(t, &secretaryFinderSuite{})
}

func (s *secretaryFinderSuite) TestRegisterNil(c *tc.C) {
	finder := s.newSecretaryFinder(map[string]lease.Secretary{})
	finder.Register("foo", nil)
	sec, err := finder.SecretaryFor("foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(sec, tc.IsNil)
}

func (s *secretaryFinderSuite) TestRegister(c *tc.C) {
	defer s.setupMocks(c).Finish()
	finder := s.newSecretaryFinder(map[string]lease.Secretary{})
	finder.Register("foo", s.secretary)
	sec, err := finder.SecretaryFor("foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(sec, tc.Equals, s.secretary)
}

func (s *secretaryFinderSuite) TestSecretaryFor(c *tc.C) {
	finder := NewSecretaryFinder(uuid.MustNewUUID().String())

	sec, err := finder.SecretaryFor("foo")
	c.Assert(err, tc.ErrorIs, errors.NotValid)
	c.Assert(sec, tc.IsNil)
}

func checkDuration(c *tc.C, secretary lease.Secretary) {
	c.Check(secretary.CheckDuration(0), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckDuration(-time.Second), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckDuration(time.Second), tc.ErrorIsNil)
}

func (s *secretaryFinderSuite) TestBackupCreationSecretary(c *tc.C) {
	finder := NewSecretaryFinder(uuid.MustNewUUID().String())

	secretary, err := finder.SecretaryFor(lease.BackupCreationNamespace)
	c.Assert(err, tc.ErrorIsNil)
	checkDuration(c, secretary)
	c.Check(secretary.CheckLease(lease.Key{}), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckLease(lease.Key{Lease: "controller"}), tc.ErrorIsNil)
	c.Check(secretary.CheckHolder(""), tc.ErrorIs, errors.NotValid)
	for _, holder := range []string{
		"0",
		"d54d55a8-bb53-45f9-abf9-2ba79329f111",
		"0:d54d55a8-bb53-45f9-abf9-2ba79329f111",
	} {
		c.Assert(secretary.CheckHolder(holder), tc.ErrorIsNil)
	}
}

func (s *secretaryFinderSuite) TestLeadershipSecretary(c *tc.C) {
	finder := NewSecretaryFinder(uuid.MustNewUUID().String())
	secretary, err := finder.SecretaryFor(lease.ApplicationLeadershipNamespace)
	c.Assert(err, tc.ErrorIsNil)
	checkDuration(c, secretary)
	c.Check(secretary.CheckLease(lease.Key{}), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckLease(lease.Key{Lease: "postgres"}), tc.ErrorIsNil)
	c.Check(secretary.CheckLease(lease.Key{Lease: "postgres/0"}), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder(""), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder("postgres"), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder("postgres/0"), tc.ErrorIsNil)
}

func (s *secretaryFinderSuite) TestObjectStoreSecretary(c *tc.C) {
	finder := NewSecretaryFinder(uuid.MustNewUUID().String())
	secretary, err := finder.SecretaryFor(lease.ObjectStoreNamespace)
	c.Assert(err, tc.ErrorIsNil)
	checkDuration(c, secretary)
	c.Check(secretary.CheckLease(lease.Key{}), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckLease(lease.Key{Lease: "postgres"}), tc.ErrorIsNil)
	c.Check(secretary.CheckLease(lease.Key{Lease: "postgres/0"}), tc.ErrorIsNil)
	c.Check(secretary.CheckHolder(""), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder("postgres"), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder("postgres/0"), tc.ErrorIs, errors.NotValid)
	c.Check(secretary.CheckHolder(objectstore.ObjectStoreLeaseHolderName), tc.ErrorIsNil)
}

func (s *secretaryFinderSuite) TestSingularSecretary(c *tc.C) {
	controllerUUID := uuid.MustNewUUID().String()
	modelUUID := uuid.MustNewUUID().String()
	finder := NewSecretaryFinder(controllerUUID)

	secretary, err := finder.SecretaryFor(lease.SingularControllerNamespace)
	c.Assert(err, tc.ErrorIsNil)
	checkDuration(c, secretary)

	c.Check(secretary.CheckLease(lease.Key{ModelUUID: modelUUID}), tc.NotNil)
	c.Check(secretary.CheckLease(lease.Key{Lease: "other-uuid", ModelUUID: modelUUID}), tc.NotNil)
	c.Check(secretary.CheckLease(lease.Key{Lease: controllerUUID, ModelUUID: modelUUID}), tc.ErrorIsNil)
	c.Check(secretary.CheckLease(lease.Key{Lease: modelUUID, ModelUUID: modelUUID}), tc.ErrorIsNil)

	c.Check(secretary.CheckHolder(""), tc.NotNil)
	c.Check(secretary.CheckHolder("not-a-tag"), tc.NotNil)
	c.Check(secretary.CheckHolder("application-postgres"), tc.NotNil)
	c.Check(secretary.CheckHolder("machine-0"), tc.ErrorIsNil)
	c.Check(secretary.CheckHolder("controller-"+controllerUUID), tc.ErrorIsNil)
}

func (s *secretaryFinderSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.secretary = NewMockSecretary(ctrl)

	return ctrl
}

func (s *secretaryFinderSuite) newSecretaryFinder(secretaries map[string]lease.Secretary) SecretaryFinder {
	return SecretaryFinder{
		secretaries: secretaries,
	}
}
