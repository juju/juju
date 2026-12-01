// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/storage"
	domainapplication "github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/rpc/jsoncodec"
	"github.com/juju/juju/rpc/params"
	"github.com/juju/juju/rpc/rpcreflect"
)

type storageSuite struct {
	baseSuite
}

func TestStorageSuite(t *testing.T) {
	tc.Run(t, &storageSuite{})
}

func (s *storageSuite) TestStorageDirectives(c *tc.C) {
	defer s.setupMocks(c).Finish()

	poolUUID := domainstorage.StoragePoolUUID(uuid.MustNewUUID().String())
	s.storageService.EXPECT().GetStoragePoolUUID(gomock.Any(), "test-pool").Return(poolUUID, nil)

	directives := map[string]storage.Directive{
		"a": {
			Pool: "test-pool",
		},
		"b": {
			Size: 123,
		},
		"c": {
			Count: 5,
		},
	}
	sdo, err := storageDirectives(c.Context(), s.storageService, directives)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(sdo, tc.DeepEquals, map[string]applicationservice.StorageDirectiveOverrides{
		"a": {PoolUUID: &poolUUID},
		"b": {Size: new(uint64(123))},
		"c": {Count: new(uint32(5))},
	})
}

func (s *storageSuite) TestGetApplicationStorageDirectives(c *tc.C) {
	defer s.setupMocks(c).Finish()
	s.setupReadAPI(c)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)

	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "kafka",
	).Return(appUUID, nil)

	s.applicationService.EXPECT().GetApplicationStorageDirectives(
		gomock.Any(), appUUID,
	).Return([]domainapplication.ApplicationStorageDirective{
		{
			Name:     "archive",
			PoolUUID: poolUUID,
			PoolName: "my-loop",
			SizeMiB:  1024,
			Count:    0,
		},
		{
			Name:     "logs",
			PoolUUID: poolUUID,
			PoolName: "rootfs",
			SizeMiB:  2048,
			Count:    3,
		},
	}, nil)

	res, err := s.api.GetApplicationStorageDirectives(
		c.Context(),
		params.ApplicationStorageDirectivesArgs{
			Args: []params.ApplicationStorageDirectivesQuery{
				{ApplicationName: "kafka"},
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Results, tc.HasLen, 1)
	c.Check(res.Results[0].Error, tc.IsNil)
	c.Check(res.Results[0].Directives, tc.DeepEquals, []params.ApplicationStorageDirective{
		{
			Name:    "archive",
			Pool:    "my-loop",
			SizeMiB: 1024,
			Count:   0,
		},
		{
			Name:    "logs",
			Pool:    "rootfs",
			SizeMiB: 2048,
			Count:   3,
		},
	})

	// Verify wire JSON preserves zero counts and ordering through the RPC codec.
	wireBytes, err := json.Marshal(res, jsoncodec.Options())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(strings.Contains(string(wireBytes), `"count":0`), tc.IsTrue)

	var decoded params.ApplicationStorageDirectivesResults
	err = json.Unmarshal(wireBytes, &decoded, jsoncodec.Options())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(decoded, tc.DeepEquals, res)
}

func (s *storageSuite) TestGetApplicationStorageDirectivesEmpty(c *tc.C) {
	defer s.setupMocks(c).Finish()
	s.setupReadAPI(c)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "ubuntu",
	).Return(appUUID, nil)
	s.applicationService.EXPECT().GetApplicationStorageDirectives(
		gomock.Any(), appUUID,
	).Return([]domainapplication.ApplicationStorageDirective{}, nil)

	res, err := s.api.GetApplicationStorageDirectives(
		c.Context(),
		params.ApplicationStorageDirectivesArgs{
			Args: []params.ApplicationStorageDirectivesQuery{
				{ApplicationName: "ubuntu"},
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Results, tc.HasLen, 1)
	c.Check(res.Results[0].Error, tc.IsNil)
	c.Check(res.Results[0].Directives, tc.HasLen, 0)
}

func (s *storageSuite) TestGetApplicationStorageDirectivesByName(c *tc.C) {
	defer s.setupMocks(c).Finish()
	s.setupReadAPI(c)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)

	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "kafka",
	).Return(appUUID, nil)
	s.applicationService.EXPECT().GetApplicationStorageDirectiveByName(
		gomock.Any(), appUUID, storage.Name("archive"),
	).Return(domainapplication.ApplicationStorageDirective{
		Name:     "archive",
		PoolUUID: poolUUID,
		PoolName: "my-loop",
		SizeMiB:  512,
		Count:    0,
	}, nil)

	res, err := s.api.GetApplicationStorageDirectives(
		c.Context(),
		params.ApplicationStorageDirectivesArgs{
			Args: []params.ApplicationStorageDirectivesQuery{
				{
					ApplicationName: "kafka",
					StorageName:     "archive",
				},
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Results, tc.HasLen, 1)
	c.Check(res.Results[0].Error, tc.IsNil)
	c.Check(res.Results[0].Directives, tc.DeepEquals, []params.ApplicationStorageDirective{
		{
			Name:    "archive",
			Pool:    "my-loop",
			SizeMiB: 512,
			Count:   0,
		},
	})
}

func (s *storageSuite) TestGetApplicationStorageDirectivesErrors(c *tc.C) {
	defer s.setupMocks(c).Finish()
	s.setupReadAPI(c)

	validAppUUID := tc.Must(c, coreapplication.NewUUID)
	deletedAfterLookupUUID := tc.Must(c, coreapplication.NewUUID)
	invalidUUIDApp := tc.Must(c, coreapplication.NewUUID)

	// Query 0: invalid storage name fails wire validation before DB lookup.
	// Query 1: invalid application name from service.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "BAD_APP!",
	).Return(coreapplication.UUID(""), applicationerrors.ApplicationNameNotValid)

	// Query 2: missing application on UUID lookup.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "missing-app",
	).Return(coreapplication.UUID(""), applicationerrors.ApplicationNotFound)

	// Query 3: missing storage directive on existing application.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "kafka",
	).Return(validAppUUID, nil)
	s.applicationService.EXPECT().GetApplicationStorageDirectiveByName(
		gomock.Any(), validAppUUID, storage.Name("unknown"),
	).Return(
		domainapplication.ApplicationStorageDirective{},
		applicationerrors.StorageNameNotSupported,
	)

	// Query 4: application removed between UUID lookup and directive lookup.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "vanishing-app",
	).Return(deletedAfterLookupUUID, nil)
	s.applicationService.EXPECT().GetApplicationStorageDirectives(
		gomock.Any(), deletedAfterLookupUUID,
	).Return(nil, applicationerrors.ApplicationNotFound)

	// Query 5: NotValid from directive read translates to CodeNotValid.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "bad-uuid-app",
	).Return(invalidUUIDApp, nil)
	s.applicationService.EXPECT().GetApplicationStorageDirectives(
		gomock.Any(), invalidUUIDApp,
	).Return(nil, coreerrors.NotValid)

	// Query 6: unexpected internal error surfaces as ServerError.
	s.applicationService.EXPECT().GetApplicationUUIDByName(
		gomock.Any(), "broken-app",
	).Return(coreapplication.UUID(""), fmt.Errorf("db boom"))

	res, err := s.api.GetApplicationStorageDirectives(
		c.Context(),
		params.ApplicationStorageDirectivesArgs{
			Args: []params.ApplicationStorageDirectivesQuery{
				{ApplicationName: "kafka", StorageName: "INVALID/NAME"},
				{ApplicationName: "BAD_APP!"},
				{ApplicationName: "missing-app"},
				{ApplicationName: "kafka", StorageName: "unknown"},
				{ApplicationName: "vanishing-app"},
				{ApplicationName: "bad-uuid-app"},
				{ApplicationName: "broken-app"},
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Results, tc.HasLen, 7)

	c.Assert(res.Results[0].Error, tc.NotNil)
	c.Check(res.Results[0].Error.Code, tc.Equals, params.CodeNotValid)

	c.Assert(res.Results[1].Error, tc.NotNil)
	c.Check(res.Results[1].Error.Code, tc.Equals, params.CodeNotValid)

	c.Assert(res.Results[2].Error, tc.NotNil)
	c.Check(res.Results[2].Error.Code, tc.Equals, params.CodeNotFound)

	c.Assert(res.Results[3].Error, tc.NotNil)
	c.Check(res.Results[3].Error.Code, tc.Equals, params.CodeNotFound)

	c.Assert(res.Results[4].Error, tc.NotNil)
	c.Check(res.Results[4].Error.Code, tc.Equals, params.CodeNotFound)

	c.Assert(res.Results[5].Error, tc.NotNil)
	c.Check(res.Results[5].Error.Code, tc.Equals, params.CodeNotValid)

	c.Assert(res.Results[6].Error, tc.NotNil)
	c.Check(res.Results[6].Error.Message, tc.Equals, "db boom")
}

func (s *storageSuite) TestGetApplicationStorageDirectivesFacadeVersioning(c *tc.C) {
	v23Type := rpcreflect.ObjTypeOf(reflect.TypeFor[*APIv23]())
	_, err := v23Type.Method("GetApplicationStorageDirectives")
	c.Check(err, tc.ErrorIsNil)
	_, err = v23Type.Method("GetApplicationStorage")
	c.Check(err, tc.ErrorIsNil)

	for _, olderType := range []reflect.Type{
		reflect.TypeFor[*APIv22](),
		reflect.TypeFor[*APIv21](),
		reflect.TypeFor[*APIv20](),
		reflect.TypeFor[*APIv19](),
	} {
		objType := rpcreflect.ObjTypeOf(olderType)
		_, err = objType.Method("GetApplicationStorageDirectives")
		c.Check(err, tc.ErrorIs, rpcreflect.ErrMethodNotFound)
	}
}

func (s *storageSuite) setupReadAPI(c *tc.C) {
	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(
		gomock.Any(),
		permission.ReadAccess,
		names.NewModelTag(s.modelUUID.String()),
	).Return(nil)
	s.newIAASAPI(c)
}
