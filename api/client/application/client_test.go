// Copyright 2014 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application_test

import (
	"context"
	"encoding/json/v2"
	stderrors "errors"
	"reflect"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/api/base/mocks"
	"github.com/juju/juju/api/client/application"
	apicharm "github.com/juju/juju/api/common/charm"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/crossmodel"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/relation"
	"github.com/juju/juju/core/storage"
	"github.com/juju/juju/domain/deployment/charm"
	coretesting "github.com/juju/juju/internal/testing"
	jujutesting "github.com/juju/juju/juju/testing"
	"github.com/juju/juju/rpc/jsoncodec"
	"github.com/juju/juju/rpc/params"
)

type applicationSuite struct{}

func TestApplicationSuite(t *testing.T) {
	tc.Run(t, &applicationSuite{})
}

func (s *applicationSuite) TestDeploy(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.ErrorResults)
	results := params.ErrorResults{Results: make([]params.ErrorResult, 1)}

	deployArgs := params.ApplicationsDeploy{
		Applications: []params.ApplicationDeploy{
			{
				CharmURL:         "ch:a-charm-1",
				CharmOrigin:      &params.CharmOrigin{Source: "charm-hub"},
				ApplicationName:  "applicationA",
				NumUnits:         1,
				ConfigYAML:       "configYAML",
				Config:           map[string]string{"foo": "bar"},
				Constraints:      constraints.MustParse("mem=4G"),
				Placement:        []*instance.Placement{{Scope: "scope", Directive: "directive"}},
				EndpointBindings: map[string]string{"foo": "bar"},
				Storage:          map[string]storage.Directive{"data": {Pool: "pool"}},
				AttachStorage:    []string{"storage-data-0"},
				Resources:        map[string]string{"foo": "bar"},
			},
		},
	}

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Deploy", deployArgs, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	args := application.DeployArgs{
		CharmID: application.CharmID{
			URL: "ch:a-charm-1",
		},
		CharmOrigin: apicharm.Origin{
			Source: apicharm.OriginCharmHub,
		},
		ApplicationName:  "applicationA",
		NumUnits:         1,
		ConfigYAML:       "configYAML",
		Config:           map[string]string{"foo": "bar"},
		Cons:             constraints.MustParse("mem=4G"),
		Placement:        []*instance.Placement{{Scope: "scope", Directive: "directive"}},
		Storage:          map[string]storage.Directive{"data": {Pool: "pool"}},
		AttachStorage:    []string{"data/0"},
		Resources:        map[string]string{"foo": "bar"},
		EndpointBindings: map[string]string{"foo": "bar"},
	}

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.Deploy(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestDeployAlreadyExists(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.ErrorResults)
	results := params.ErrorResults{Results: []params.ErrorResult{{Error: &params.Error{Message: "application already exists", Code: params.CodeAlreadyExists}}}}

	deployArgs := params.ApplicationsDeploy{
		Applications: []params.ApplicationDeploy{
			{
				CharmURL:         "ch:a-charm-1",
				CharmOrigin:      &params.CharmOrigin{Source: "charm-hub"},
				ApplicationName:  "applicationA",
				NumUnits:         1,
				ConfigYAML:       "configYAML",
				Config:           map[string]string{"foo": "bar"},
				Constraints:      constraints.MustParse("mem=4G"),
				Placement:        []*instance.Placement{{Scope: "scope", Directive: "directive"}},
				EndpointBindings: map[string]string{"foo": "bar"},
				Storage:          map[string]storage.Directive{"data": {Pool: "pool"}},
				AttachStorage:    []string{"storage-data-0"},
				Resources:        map[string]string{"foo": "bar"},
			},
		},
	}

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Deploy", deployArgs, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	args := application.DeployArgs{
		CharmID: application.CharmID{
			URL: "ch:a-charm-1",
		},
		CharmOrigin: apicharm.Origin{
			Source: apicharm.OriginCharmHub,
		},
		ApplicationName:  "applicationA",
		NumUnits:         1,
		ConfigYAML:       "configYAML",
		Config:           map[string]string{"foo": "bar"},
		Cons:             constraints.MustParse("mem=4G"),
		Placement:        []*instance.Placement{{Scope: "scope", Directive: "directive"}},
		Storage:          map[string]storage.Directive{"data": {Pool: "pool"}},
		AttachStorage:    []string{"data/0"},
		Resources:        map[string]string{"foo": "bar"},
		EndpointBindings: map[string]string{"foo": "bar"},
	}

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.Deploy(c.Context(), args)
	c.Assert(err, tc.ErrorMatches, `application already exists`)
}

func (s *applicationSuite) TestDeployAttachStorageMultipleUnits(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	args := application.DeployArgs{
		NumUnits:      2,
		AttachStorage: []string{"data/0"},
	}
	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.Deploy(c.Context(), args)
	c.Assert(err, tc.ErrorMatches, "cannot attach existing storage when more than one unit is requested")
}

func (s *applicationSuite) TestAddUnits(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.AddApplicationUnitsResults)
	results := params.AddApplicationUnitsResults{
		Units: []string{"foo/0"},
	}

	args := params.AddApplicationUnits{
		ApplicationName: "foo",
		NumUnits:        1,
		Placement:       []*instance.Placement{{Scope: "scope", Directive: "directive"}},
		AttachStorage:   []string{"storage-data-0"},
	}

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "AddUnits", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)
	units, err := client.AddUnits(c.Context(), application.AddUnitsParams{
		ApplicationName: "foo",
		NumUnits:        1,
		Placement:       []*instance.Placement{{Scope: "scope", Directive: "directive"}},
		AttachStorage:   []string{"data/0"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(units, tc.DeepEquals, []string{"foo/0"})
}

func (s *applicationSuite) TestAddUnitsAttachStorageMultipleUnits(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.AddUnits(c.Context(), application.AddUnitsParams{
		NumUnits:      2,
		AttachStorage: []string{"data/0"},
	})
	c.Assert(err, tc.ErrorMatches, "cannot attach existing storage when more than one unit is requested")
}

func (s *applicationSuite) TestApplicationGetCharmURLOrigin(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.CharmURLOriginResult)
	results := params.CharmURLOriginResult{
		URL:    "ch:curl",
		Origin: params.CharmOrigin{Risk: "edge"},
	}
	args := params.ApplicationGet{
		ApplicationName: "application",
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "GetCharmURLOrigin", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)

	curl, origin, err := client.GetCharmURLOrigin(c.Context(), "application")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(curl, tc.DeepEquals, charm.MustParseURL("ch:curl"))
	c.Assert(origin, tc.DeepEquals, apicharm.Origin{
		Risk: "edge",
	})
}

func (s *applicationSuite) TestSetCharm(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	toUint64Ptr := func(v uint64) *uint64 {
		return &v
	}

	args := params.ApplicationSetCharmV2{
		ApplicationName: "application",
		CharmURL:        "ch:application-1",
		CharmOrigin: &params.CharmOrigin{
			Source: "charm-hub",
			Risk:   "edge",
		},
		Channel: "edge",
		ConfigSettings: map[string]string{
			"a": "b",
			"c": "d",
		},
		ConfigSettingsYAML: "yaml",
		Force:              true,
		ForceBase:          true,
		ForceUnits:         true,
		StorageDirectives: map[string]params.StorageDirectives{
			"a": {Pool: "radiant"},
			"b": {Count: toUint64Ptr(123)},
			"c": {SizeMiB: toUint64Ptr(123)},
		},
	}

	c.Assert(args.ConfigSettingsYAML, tc.Equals, "yaml")
	c.Assert(args.Force, tc.Equals, true)
	c.Assert(args.ForceBase, tc.Equals, true)
	c.Assert(args.ForceUnits, tc.Equals, true)
	c.Assert(args.StorageDirectives, tc.DeepEquals, map[string]params.StorageDirectives{
		"a": {Pool: "radiant"},
		"b": {Count: toUint64Ptr(123)},
		"c": {SizeMiB: toUint64Ptr(123)},
	})

	cfg := application.SetCharmConfig{
		ApplicationName: "application",
		CharmID: application.CharmID{
			URL: "ch:application-1",
			Origin: apicharm.Origin{
				Source: "charm-hub",
				Risk:   "edge",
			},
		},
		ConfigSettings: map[string]string{
			"a": "b",
			"c": "d",
		},
		ConfigSettingsYAML: "yaml",
		Force:              true,
		ForceBase:          true,
		ForceUnits:         true,
		StorageDirectives: map[string]storage.Directive{
			"a": {Pool: "radiant"},
			"b": {Count: 123},
			"c": {Size: 123},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "SetCharm", args, nil).Return(nil)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.SetCharm(c.Context(), cfg)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestDestroyApplications(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	expectedResults := []params.DestroyApplicationResult{{
		Error: &params.Error{Message: "boo"},
	}, {
		Info: &params.DestroyApplicationInfo{
			DestroyedStorage: []params.Entity{{Tag: "storage-pgdata-0"}},
			DetachedStorage:  []params.Entity{{Tag: "storage-pgdata-1"}},
			DestroyedUnits:   []params.Entity{{Tag: "unit-bar-1"}},
		},
	}}
	delay := 1 * time.Minute
	result := new(params.DestroyApplicationResults)
	results := params.DestroyApplicationResults{Results: expectedResults}
	args := params.DestroyApplicationsParams{
		Applications: []params.DestroyApplicationParams{
			{ApplicationTag: "application-foo", Force: true, MaxWait: &delay},
			{ApplicationTag: "application-bar", Force: true, MaxWait: &delay},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyApplication", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.DestroyApplications(c.Context(), application.DestroyApplicationsParams{
		Applications: []string{"foo", "bar"},
		Force:        true,
		MaxWait:      &delay,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, expectedResults)
}

func (s *applicationSuite) TestDestroyApplicationsArity(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.DestroyApplicationResults)
	results := params.DestroyApplicationResults{}
	args := params.DestroyApplicationsParams{
		Applications: []params.DestroyApplicationParams{
			{ApplicationTag: "application-foo"},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyApplication", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.DestroyApplications(c.Context(), application.DestroyApplicationsParams{
		Applications: []string{"foo"},
	})
	c.Assert(err, tc.ErrorMatches, `expected 1 result\(s\), got 0`)
}

func (s *applicationSuite) TestDestroyApplicationsInvalidIds(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	expectedResults := []params.DestroyApplicationResult{{
		Error: &params.Error{Message: `application name "!" not valid`},
	}, {
		Info: &params.DestroyApplicationInfo{},
	}}
	result := new(params.DestroyApplicationResults)
	results := params.DestroyApplicationResults{expectedResults[1:]}

	applications := []params.DestroyApplicationParams{
		{ApplicationTag: names.NewApplicationTag("foo").String()},
	}
	args := params.DestroyApplicationsParams{Applications: applications}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyApplication", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.DestroyApplications(c.Context(), application.DestroyApplicationsParams{
		Applications: []string{"!", "foo"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, expectedResults)
}

func (s *applicationSuite) TestDestroyConsumedApplicationsArity(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.ErrorResults)
	results := params.ErrorResults{}
	force := false
	args := params.DestroyConsumedApplicationsParams{
		Applications: []params.DestroyConsumedApplicationParams{
			{ApplicationTag: names.NewApplicationTag("foo").String(), Force: &force},
		},
	}
	destroyParams := application.DestroyConsumedApplicationParams{
		[]string{"foo"}, false, nil,
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyConsumedApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.DestroyConsumedApplication(c.Context(), destroyParams)
	c.Assert(err, tc.ErrorMatches, `expected 1 result\(s\), got 0`)
}

func (s *applicationSuite) TestDestroyConsumedApplications(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	noWait := 1 * time.Minute
	force := true
	result := new(params.ErrorResults)
	expectedResults := []params.ErrorResult{{}, {}}
	results := params.ErrorResults{expectedResults}
	args := params.DestroyConsumedApplicationsParams{
		Applications: []params.DestroyConsumedApplicationParams{
			{ApplicationTag: "application-foo", Force: &force, MaxWait: &noWait},
			{ApplicationTag: "application-bar", Force: &force, MaxWait: &noWait},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyConsumedApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	destroyParams := application.DestroyConsumedApplicationParams{
		[]string{"foo"}, false, &noWait,
	}
	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.DestroyConsumedApplication(c.Context(), destroyParams)
	c.Check(err, tc.ErrorMatches, "--force is required when --max-wait is provided")
	c.Check(res, tc.HasLen, 0)

	destroyParams = application.DestroyConsumedApplicationParams{
		[]string{"foo", "bar"}, force, &noWait,
	}
	res, err = client.DestroyConsumedApplication(c.Context(), destroyParams)
	c.Check(err, tc.ErrorIsNil)
	c.Check(res, tc.HasLen, 2)
}

func (s *applicationSuite) TestDestroyUnits(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	expectedResults := []params.DestroyUnitResult{{
		Error: &params.Error{Message: "boo"},
	}, {
		Info: &params.DestroyUnitInfo{
			DestroyedStorage: []params.Entity{{Tag: "storage-pgdata-0"}},
			DetachedStorage:  []params.Entity{{Tag: "storage-pgdata-1"}},
		},
	}}
	result := new(params.DestroyUnitResults)
	results := params.DestroyUnitResults{expectedResults}
	delay := 1 * time.Minute

	args := params.DestroyUnitsParams{
		Units: []params.DestroyUnitParams{
			{UnitTag: "unit-foo-0", Force: true, MaxWait: &delay},
			{UnitTag: "unit-bar-1", Force: true, MaxWait: &delay},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyUnit", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.DestroyUnits(c.Context(), application.DestroyUnitsParams{
		Units:   []string{"foo/0", "bar/1"},
		Force:   true,
		MaxWait: &delay,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, expectedResults)
}

func (s *applicationSuite) TestDestroyUnitsArity(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.DestroyUnitResults)
	results := params.DestroyUnitResults{}
	args := params.DestroyUnitsParams{
		Units: []params.DestroyUnitParams{
			{UnitTag: names.NewUnitTag("foo/0").String()},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyUnit", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.DestroyUnits(c.Context(), application.DestroyUnitsParams{
		Units: []string{"foo/0"},
	})
	c.Assert(err, tc.ErrorMatches, `expected 1 result\(s\), got 0`)
}

func (s *applicationSuite) TestDestroyUnitsInvalidIds(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	expectedResults := []params.DestroyUnitResult{{
		Error: &params.Error{Message: `unit ID "!" not valid`},
	}, {
		Info: &params.DestroyUnitInfo{},
	}}
	result := new(params.DestroyUnitResults)
	results := params.DestroyUnitResults{expectedResults[1:]}
	args := params.DestroyUnitsParams{
		Units: []params.DestroyUnitParams{
			{UnitTag: names.NewUnitTag("foo/0").String()},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyUnit", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.DestroyUnits(c.Context(), application.DestroyUnitsParams{
		Units: []string{"!", "foo/0"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, expectedResults)
}

func (s *applicationSuite) TestConsume(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	offer := params.ApplicationOfferDetailsV5{
		SourceModelTag:         "source model",
		OfferName:              "an offer",
		OfferUUID:              "offer-uuid",
		OfferURL:               "offer url",
		ApplicationDescription: "description",
		Endpoints:              []params.RemoteEndpoint{{Name: "endpoint"}},
	}
	mac, err := jujutesting.NewMacaroon("id")
	c.Assert(err, tc.ErrorIsNil)
	controllerInfo := &params.ExternalControllerInfo{
		ControllerTag: coretesting.ControllerTag.String(),
		Alias:         "controller-alias",
		Addrs:         []string{"192.168.1.0"},
		CACert:        coretesting.CACert,
	}

	result := new(params.ErrorResults)
	results := params.ErrorResults{Results: []params.ErrorResult{{}}}
	args := params.ConsumeApplicationArgsV5{
		Args: []params.ConsumeApplicationArgV5{
			{
				ApplicationAlias:          "alias",
				ApplicationOfferDetailsV5: offer,
				Macaroon:                  mac,
				ControllerInfo:            controllerInfo,
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Consume", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	name, err := client.Consume(c.Context(), crossmodel.ConsumeApplicationArgs{
		Offer:            offer,
		ApplicationAlias: "alias",
		Macaroon:         mac,
		ControllerInfo: &crossmodel.ControllerInfo{
			ControllerUUID: coretesting.ControllerTag.Id(),
			Alias:          "controller-alias",
			Addrs:          controllerInfo.Addrs,
			CACert:         controllerInfo.CACert,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(name, tc.Equals, "alias")
}

func (s *applicationSuite) TestDestroyRelation(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	false_ := false
	true_ := true
	zero := time.Minute * 1
	for _, t := range []struct {
		force   *bool
		maxWait *time.Duration
	}{
		{},
		{force: &true_},
		{force: &false_},
		{maxWait: &zero},
		{force: &false_, maxWait: &zero},
		{force: &true_, maxWait: &zero},
	} {
		args := params.DestroyRelation{
			Endpoints: []string{"ep1", "ep2"},
			Force:     t.force,
			MaxWait:   t.maxWait,
		}
		mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
		mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyRelation", args, nil).Return(nil)

		client := application.NewClientFromCaller(mockFacadeCaller)
		err := client.DestroyRelation(c.Context(), t.force, t.maxWait, "ep1", "ep2")
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *applicationSuite) TestDestroyRelationId(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	false_ := false
	true_ := true
	zero := time.Minute * 1
	for _, t := range []struct {
		force   *bool
		maxWait *time.Duration
	}{
		{},
		{force: &true_},
		{force: &false_},
		{maxWait: &zero},
		{force: &false_, maxWait: &zero},
		{force: &true_, maxWait: &zero},
	} {
		args := params.DestroyRelation{
			RelationId: 123,
			Force:      t.force,
			MaxWait:    t.maxWait,
		}
		mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
		mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DestroyRelation", args, nil).Return(nil)

		client := application.NewClientFromCaller(mockFacadeCaller)
		err := client.DestroyRelationId(c.Context(), 123, t.force, t.maxWait)
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *applicationSuite) TestSetRelationSuspended(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.RelationSuspendedArgs{
		Args: []params.RelationSuspendedArg{
			{
				RelationId: 123,
				Suspended:  true,
				Message:    "message",
			}, {
				RelationId: 456,
				Suspended:  true,
				Message:    "message",
			}},
	}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{{}, {}},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "SetRelationsSuspended", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.SetRelationSuspended(c.Context(), []int{123, 456}, true, "message")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestSetRelationSuspendedArity(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.RelationSuspendedArgs{
		Args: []params.RelationSuspendedArg{
			{
				RelationId: 123,
				Suspended:  true,
				Message:    "message",
			}, {
				RelationId: 456,
				Suspended:  true,
				Message:    "message",
			}},
	}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{{}},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "SetRelationsSuspended", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.SetRelationSuspended(c.Context(), []int{123, 456}, true, "message")
	c.Assert(err, tc.ErrorMatches, "expected 2 results, got 1")
}

func (s *applicationSuite) TestAddRelation(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.AddRelation{
		Endpoints: []string{"ep1", "ep2"},
		ViaCIDRs:  []string{"cidr1", "cidr2"},
	}
	result := new(params.AddRelationResults)
	results := params.AddRelationResults{
		Endpoints: map[string]params.CharmRelation{
			"ep1": {Name: "foo"},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "AddRelation", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})
	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.AddRelation(c.Context(), []string{"ep1", "ep2"}, []string{"cidr1", "cidr2"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Endpoints, tc.DeepEquals, map[string]params.CharmRelation{
		"ep1": {Name: "foo"},
	})
}

func (s *applicationSuite) TestGetConfig(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ApplicationGetArgs{Args: []params.ApplicationGet{
		{ApplicationName: "foo"},
		{ApplicationName: "bar"},
	}}
	fooConfig := map[string]any{
		"outlook": map[string]any{
			"description": "No default outlook.",
			"source":      "unset",
			"type":        "string",
		},
		"skill-level": map[string]any{
			"description": "A number indicating skill.",
			"source":      "user",
			"type":        "int",
			"value":       42,
		}}
	barConfig := map[string]any{
		"title": map[string]any{
			"default":     "My Title",
			"description": "A descriptive title used for the application.",
			"source":      "user",
			"type":        "string",
			"value":       "bar",
		},
		"username": map[string]any{
			"default":     "admin001",
			"description": "The name of the initial account (given admin permissions).",
			"source":      "default",
			"type":        "string",
			"value":       "admin001",
		},
	}
	result := new(params.ApplicationGetConfigResults)
	results := params.ApplicationGetConfigResults{
		Results: []params.ConfigResult{
			{Config: fooConfig}, {Config: barConfig},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "CharmConfig", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.GetConfig(c.Context(), "foo", "bar")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, []map[string]any{
		fooConfig, barConfig,
	})
}

func (s *applicationSuite) TestGetConstraints(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	fooConstraints := constraints.MustParse("mem=4G")
	barConstraints := constraints.MustParse("mem=128G", "cores=64")
	result := new(params.ApplicationGetConstraintsResults)
	results := params.ApplicationGetConstraintsResults{
		Results: []params.ApplicationConstraint{
			{Constraints: fooConstraints}, {Constraints: barConstraints},
		},
	}
	args := params.Entities{
		Entities: []params.Entity{
			{"application-foo"}, {"application-bar"},
		}}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "GetConstraints", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.GetConstraints(c.Context(), "foo", "bar")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, []constraints.Value{
		fooConstraints, barConstraints,
	})
}

func (s *applicationSuite) TestGetConstraintsError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	fooConstraints := constraints.MustParse("mem=4G")
	args := params.Entities{
		Entities: []params.Entity{
			{"application-foo"}, {"application-bar"},
		}}
	result := new(params.ApplicationGetConstraintsResults)
	results := params.ApplicationGetConstraintsResults{
		Results: []params.ApplicationConstraint{
			{Constraints: fooConstraints},
			{Error: &params.Error{Message: "oh no"}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "GetConstraints", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.GetConstraints(c.Context(), "foo", "bar")
	c.Assert(err, tc.ErrorMatches, `unable to get constraints for "bar": oh no`)
	c.Assert(res, tc.IsNil)
}

func (s *applicationSuite) TestSetConfig(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	fooConfig := map[string]string{
		"foo":   "bar",
		"level": "high",
	}
	fooConfigYaml := "foo"
	args := params.ConfigSetArgs{
		Args: []params.ConfigSet{{
			ApplicationName: "foo",
			Config:          fooConfig,
			ConfigYAML:      fooConfigYaml,
		}}}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{
			{Error: &params.Error{Message: "FAIL"}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "SetConfigs", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.SetConfig(c.Context(), "foo", fooConfigYaml, fooConfig)
	c.Assert(err, tc.ErrorMatches, "FAIL")
}

func (s *applicationSuite) TestUnsetApplicationConfig(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ApplicationConfigUnsetArgs{
		Args: []params.ApplicationUnset{{
			ApplicationName: "foo",
			Options:         []string{"option"},
		}},
	}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{
			{Error: &params.Error{Message: "FAIL"}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "UnsetApplicationsConfig", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.UnsetApplicationConfig(c.Context(), "foo", []string{"option"})
	c.Assert(err, tc.ErrorMatches, "FAIL")
}

func (s *applicationSuite) TestResolveUnitErrors(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.UnitsResolved{
		Retry: true,
		Tags: params.Entities{
			Entities: []params.Entity{
				{Tag: "unit-mysql-0"},
				{Tag: "unit-mysql-1"},
			},
		},
	}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: make([]params.ErrorResult, 1),
	}
	units := []string{"mysql/0", "mysql/1"}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ResolveUnitErrors", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.ResolveUnitErrors(c.Context(), units, false, true)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestResolveUnitErrorsUnitsAll(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	units := []string{"mysql/0"}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.ResolveUnitErrors(c.Context(), units, true, false)
	c.Assert(err, tc.NotNil)
	c.Assert(err.Error(), tc.Equals, "specifying units with all=true not supported")
}

func (s *applicationSuite) TestResolveUnitDuplicate(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	units := []string{"mysql/0", "mysql/1", "mysql/0"}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.ResolveUnitErrors(c.Context(), units, false, false)
	c.Assert(err, tc.NotNil)
	c.Assert(err.Error(), tc.Equals, "duplicate unit specified")
}

func (s *applicationSuite) TestResolveUnitErrorsInvalidUnit(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	units := []string{"mysql"}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.ResolveUnitErrors(c.Context(), units, false, false)
	c.Assert(err, tc.NotNil)
	c.Assert(err.Error(), tc.Equals, `unit name "mysql" not valid`)
}

func (s *applicationSuite) TestResolveUnitErrorsAll(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.UnitsResolved{
		All: true,
	}
	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: make([]params.ErrorResult, 1),
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ResolveUnitErrors", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.ResolveUnitErrors(c.Context(), nil, true, false)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestScaleApplication(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", Scale: 5, Force: true},
		}}
	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Info: &params.ScaleApplicationInfo{Scale: 5}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	res, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		Scale:           5,
		Force:           true,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, params.ScaleApplicationResult{
		Info: &params.ScaleApplicationInfo{Scale: 5},
	})
}

func (s *applicationSuite) TestScaleApplicationAttachStorage(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", ScaleChange: 1, Force: true, AttachStorage: []string{"foo/1"}},
		}}
	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Info: &params.ScaleApplicationInfo{Scale: 1}},
		},
	}
	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	res, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		ScaleChange:     1,
		Force:           true,
		AttachStorage:   []string{"foo/1"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, params.ScaleApplicationResult{
		Info: &params.ScaleApplicationInfo{Scale: 1},
	})
}

func (s *applicationSuite) TestScaleApplicationAttachStorageMultipleUnits(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		ScaleChange:     2,
		Force:           true,
		AttachStorage:   []string{"foo/1"},
	})
	c.Assert(err, tc.ErrorMatches, "cannot attach existing storage when more than one unit is requested")
}

func (s *applicationSuite) TestScaleApplicationAttachStorageAPIVersionNotSupported(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(20).AnyTimes()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		ScaleChange:     1,
		Force:           true,
		AttachStorage:   []string{"foo/1"},
	})
	c.Assert(err, tc.ErrorMatches, "scale application with attach storage on this version of Juju not implemented")
}

func (s *applicationSuite) TestScaleApplicationV21WithAttachStorage(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{
				ApplicationTag: "application-foo",
				ScaleChange:    1,
				Force:          true,
				AttachStorage:  []string{"foo/1"},
			},
		}}
	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Info: &params.ScaleApplicationInfo{Scale: 2}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	res, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		ScaleChange:     1,
		Force:           true,
		AttachStorage:   []string{"foo/1"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, params.ScaleApplicationResult{
		Info: &params.ScaleApplicationInfo{Scale: 2},
	})
}

func (s *applicationSuite) TestChangeScaleApplication(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", ScaleChange: 5},
		}}
	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Info: &params.ScaleApplicationInfo{Scale: 7}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	res, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		ScaleChange:     5,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, params.ScaleApplicationResult{
		Info: &params.ScaleApplicationInfo{Scale: 7},
	})
}

func (s *applicationSuite) TestScaleApplicationArity(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", Scale: 5},
		}}
	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Info: &params.ScaleApplicationInfo{Scale: 5}},
			{Info: &params.ScaleApplicationInfo{Scale: 3}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		Scale:           5,
	})
	c.Assert(err, tc.ErrorMatches, "expected 1 result, got 2")
}

func (s *applicationSuite) TestScaleApplicationValidation(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	client := application.NewClientFromCaller(mockFacadeCaller)
	for i, test := range []struct {
		scale       int
		scaleChange int
		errorStr    string
	}{{
		scale:       5,
		scaleChange: 5,
		errorStr:    "requesting both scale and scale-change not valid",
	}, {
		scale:       -1,
		scaleChange: 0,
		errorStr:    "scale < 0 not valid",
	}} {
		c.Logf("test #%d", i)
		_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
			ApplicationName: "foo",
			Scale:           test.scale,
			ScaleChange:     test.scaleChange,
		})
		c.Assert(err, tc.ErrorMatches, test.errorStr)
	}
}

func (s *applicationSuite) TestScaleApplicationError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{
		Results: []params.ScaleApplicationResult{
			{Error: &params.Error{Message: "boom"}},
		},
	}
	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", Scale: 5},
		}}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		Scale:           5,
	})
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *applicationSuite) TestScaleApplicationCallError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	result := new(params.ScaleApplicationResults)
	results := params.ScaleApplicationResults{}
	args := params.ScaleApplicationsParamsV2{
		Applications: []params.ScaleApplicationParamsV2{
			{ApplicationTag: "application-foo", Scale: 5},
		}}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ScaleApplications", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return errors.New("boom")
		})

	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(21).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	_, err := client.ScaleApplication(c.Context(), application.ScaleApplicationParams{
		ApplicationName: "foo",
		Scale:           5,
	})
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *applicationSuite) TestApplicationsInfoCallError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{make([]params.Entity, 0)}
	result := new(params.ApplicationInfoResults)
	results := params.ApplicationInfoResults{make([]params.ApplicationInfoResult, 0)}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ApplicationsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return errors.New("boom")
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.ApplicationsInfo(c.Context(), nil)
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *applicationSuite) TestApplicationsInfo(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{
		Entities: []params.Entity{
			{Tag: "application-foo"},
			{Tag: "application-bar"},
		}}
	result := new(params.ApplicationInfoResults)
	results := params.ApplicationInfoResults{
		Results: []params.ApplicationInfoResult{
			{Error: &params.Error{Message: "boom"}},
			{Result: &params.ApplicationResult{
				Tag:       "application-bar",
				Charm:     "charm-bar",
				Base:      params.Base{Name: "ubuntu", Channel: "12.10"},
				Channel:   "development",
				Principal: true,
				EndpointBindings: map[string]string{
					relation.JujuInfo: "myspace",
				},
				Remote: true,
			},
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ApplicationsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.ApplicationsInfo(
		c.Context(),
		[]names.ApplicationTag{
			names.NewApplicationTag("foo"),
			names.NewApplicationTag("bar"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, []params.ApplicationInfoResult{
		{Error: &params.Error{Message: "boom"}},
		{Result: &params.ApplicationResult{
			Tag:       "application-bar",
			Charm:     "charm-bar",
			Base:      params.Base{Name: "ubuntu", Channel: "12.10"},
			Channel:   "development",
			Principal: true,
			EndpointBindings: map[string]string{
				relation.JujuInfo: "myspace",
			},
			Remote: true,
		}},
	})
}

func (s *applicationSuite) TestApplicationsInfoResultMismatch(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{[]params.Entity{
		{Tag: names.NewApplicationTag("foo").String()},
		{Tag: names.NewApplicationTag("bar").String()},
	}}
	result := new(params.ApplicationInfoResults)
	results := params.ApplicationInfoResults{
		Results: []params.ApplicationInfoResult{
			{Error: &params.Error{Message: "boom"}},
			{Error: &params.Error{Message: "boom again"}},
			{Result: &params.ApplicationResult{Tag: "application-bar"}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "ApplicationsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.ApplicationsInfo(
		c.Context(),
		[]names.ApplicationTag{
			names.NewApplicationTag("foo"),
			names.NewApplicationTag("bar"),
		},
	)
	c.Assert(err, tc.ErrorMatches, "expected 2 results, got 3")
}

func (s *applicationSuite) TestUnitsInfoCallError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{make([]params.Entity, 0)}
	result := new(params.UnitInfoResults)
	results := params.UnitInfoResults{}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "UnitsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return errors.New("boom")
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.UnitsInfo(c.Context(), nil)
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *applicationSuite) TestUnitsInfo(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{
		Entities: []params.Entity{
			{Tag: "unit-foo-0"},
			{Tag: "unit-bar-1"},
		}}
	result := new(params.UnitInfoResults)
	results := params.UnitInfoResults{
		Results: []params.UnitInfoResult{
			{Error: &params.Error{Message: "boom"}},
			{Result: &params.UnitResult{
				Tag:             "unit-bar-1",
				WorkloadVersion: "666",
				Machine:         "1",
				OpenedPorts:     []string{"80"},
				PublicAddress:   "10.0.0.1",
				Charm:           "charm-bar",
				Leader:          true,
				RelationData: []params.EndpointRelationData{{
					Endpoint:        "db",
					CrossModel:      true,
					RelatedEndpoint: "server",
					ApplicationData: map[string]any{"foo": "bar"},
					UnitRelationData: map[string]params.RelationData{
						"baz": {
							InScope:  true,
							UnitData: map[string]any{"hello": "world"},
						},
					},
				}},
				ProviderId: "provider-id",
				Address:    "192.168.1.1",
			}},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "UnitsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	res, err := client.UnitsInfo(
		c.Context(),
		[]names.UnitTag{
			names.NewUnitTag("foo/0"),
			names.NewUnitTag("bar/1"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.DeepEquals, []application.UnitInfo{
		{Error: stderrors.New("boom")},
		{
			Tag:             "unit-bar-1",
			WorkloadVersion: "666",
			Machine:         "1",
			OpenedPorts:     []string{"80"},
			PublicAddress:   "10.0.0.1",
			Charm:           "charm-bar",
			Leader:          true,
			RelationData: []application.EndpointRelationData{{
				Endpoint:        "db",
				CrossModel:      true,
				RelatedEndpoint: "server",
				ApplicationData: map[string]any{"foo": "bar"},
				UnitRelationData: map[string]application.RelationData{
					"baz": {
						InScope:  true,
						UnitData: map[string]any{"hello": "world"},
					},
				},
			}},
			ProviderId: "provider-id",
			Address:    "192.168.1.1",
		},
	})
}

func (s *applicationSuite) TestUnitsInfoResultMismatch(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{
		Entities: []params.Entity{
			{Tag: "unit-foo-0"},
			{Tag: "unit-bar-1"},
		}}
	result := new(params.UnitInfoResults)
	results := params.UnitInfoResults{Results: []params.UnitInfoResult{
		{}, {}, {},
	}}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "UnitsInfo", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	_, err := client.UnitsInfo(
		c.Context(),
		[]names.UnitTag{
			names.NewUnitTag("foo/0"),
			names.NewUnitTag("bar/1"),
		},
	)
	c.Assert(err, tc.ErrorMatches, "expected 2 results, got 3")
}

func (s *applicationSuite) TestExpose(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ApplicationExpose{
		ApplicationName: "foo",
		ExposedEndpoints: map[string]params.ExposedEndpoint{
			"": {
				ExposeToCIDRs: []string{"0.0.0.0/0"},
			},
			"foo": {
				ExposeToSpaces: []string{"outer"},
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Expose", args, nil).Return(nil)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.Expose(
		c.Context(),
		"foo", map[string]params.ExposedEndpoint{
			"": {
				ExposeToCIDRs: []string{"0.0.0.0/0"},
			},
			"foo": {
				ExposeToSpaces: []string{"outer"},
			},
		})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestUnexpose(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.ApplicationUnexpose{
		ApplicationName:  "foo",
		ExposedEndpoints: []string{"foo"},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Unexpose", args, nil).Return(nil)

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.Unexpose(c.Context(), "foo", []string{"foo"})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestLeader(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entity{Tag: names.NewApplicationTag("ubuntu").String()}
	result := new(params.StringResult)
	results := params.StringResult{Result: "ubuntu/42"}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "Leader", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	obtainedUnit, err := client.Leader(c.Context(), "ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedUnit, tc.Equals, "ubuntu/42")
}

func (s *applicationSuite) TestDeployFromRepository(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.DeployFromRepositoryArgs{
		Args: []params.DeployFromRepositoryArg{{
			ApplicationName: "jammy",
			CharmName:       "ubuntu",
			Base: &params.Base{
				Name:    "ubuntu",
				Channel: "22.04",
			},
		}},
	}
	stable := "stable"
	candidate := "candidate"
	result := new(params.DeployFromRepositoryResults)
	results := params.DeployFromRepositoryResults{
		Results: []params.DeployFromRepositoryResult{{
			Errors: []*params.Error{
				{Message: "one"},
				{Message: "two"},
				{Message: "three"},
			},
			Info: params.DeployFromRepositoryInfo{
				Channel:      candidate,
				Architecture: "arm64",
				Base: params.Base{
					Name:    "ubuntu",
					Channel: "22.04",
				},
				EffectiveChannel: &stable,
				Name:             "ubuntu",
				Revision:         7,
			},
			PendingResourceUploads: nil,
		}},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(gomock.Any(), "DeployFromRepository", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	arg := application.DeployFromRepositoryArg{
		CharmName:       "ubuntu",
		ApplicationName: "jammy",
		Base:            &corebase.Base{OS: "ubuntu", Channel: corebase.Channel{Track: "22.04"}},
	}
	client := application.NewClientFromCaller(mockFacadeCaller)
	info, _, errs := client.DeployFromRepository(c.Context(), arg)
	c.Assert(errs, tc.HasLen, 3)
	c.Assert(errs[0], tc.ErrorMatches, "one")
	c.Assert(errs[1], tc.ErrorMatches, "two")
	c.Assert(errs[2], tc.ErrorMatches, "three")

	c.Assert(info, tc.DeepEquals, application.DeployInfo{
		Channel:      candidate,
		Architecture: "arm64",
		Base: corebase.Base{
			OS:      "ubuntu",
			Channel: corebase.Channel{Track: "22.04", Risk: "stable"},
		},
		EffectiveChannel: &stable,
		Name:             "ubuntu",
		Revision:         7,
	})

}

func (s *applicationSuite) TestGetApplicationStorageSuccessful(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{
		Entities: []params.Entity{
			{Tag: "application-storage-block"},
		}}

	sbSize := uint64(5)
	sbCount := uint64(1)

	result := new(params.ApplicationStorageGetResults)
	results := params.ApplicationStorageGetResults{
		Results: []params.ApplicationStorageGetResult{
			{
				StorageConstraints: map[string]params.StorageDirectives{
					"storage-block": {
						Pool:    "loop",
						SizeMiB: &sbSize,
						Count:   &sbCount,
					},
				},
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(context.Background(), "GetApplicationStorage", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	info, err := client.GetApplicationStorage("storage-block")

	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.StorageConstraints, tc.DeepEquals, map[string]storage.Directive{
		"storage-block": {
			Pool:  "loop",
			Size:  uint64(5),
			Count: uint64(1),
		},
	})
}

func (s *applicationSuite) TestGetApplicationStorageServerError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	args := params.Entities{
		Entities: []params.Entity{
			{Tag: "application-storage-block"},
		}}

	result := new(params.ApplicationStorageGetResults)
	results := params.ApplicationStorageGetResults{
		Results: []params.ApplicationStorageGetResult{
			{
				Error: &params.Error{
					Code:    params.CodeNotFound,
					Message: "Not Found Error",
				},
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(context.Background(), "GetApplicationStorage", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	client := application.NewClientFromCaller(mockFacadeCaller)
	info, err := client.GetApplicationStorage("storage-block")

	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.Error, tc.ErrorIs, errors.NotFound)
}

func (s *applicationSuite) TestUpdateApplicationStorageSuccessful(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	sbSize := uint64(5)
	sbCount := uint64(1)

	args := params.ApplicationStorageUpdateRequest{
		ApplicationStorageUpdates: []params.ApplicationStorageUpdate{
			{ApplicationTag: "application-storage-block", StorageDirectives: map[string]params.StorageDirectives{
				"storage-block": {
					Pool:    "loop",
					SizeMiB: &sbSize,
					Count:   &sbCount,
				},
			}},
		}}

	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{
			{
				Error: nil,
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(context.Background(), "UpdateApplicationStorage", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	applicationStorageUpdate := application.ApplicationStorageUpdate{
		ApplicationTag: names.NewApplicationTag("storage-block"), StorageConstraints: map[string]storage.Directive{
			"storage-block": {
				Pool:  "loop",
				Size:  uint64(5),
				Count: uint64(1),
			},
		},
	}

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.UpdateApplicationStorage(applicationStorageUpdate)

	c.Assert(err, tc.IsNil)
}

func (s *applicationSuite) TestUpdateApplicationStorageServerError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	sbSize := uint64(5)
	sbCount := uint64(1)

	args := params.ApplicationStorageUpdateRequest{
		ApplicationStorageUpdates: []params.ApplicationStorageUpdate{
			{ApplicationTag: "application-storage-block", StorageDirectives: map[string]params.StorageDirectives{
				"storage-block": {
					Pool:    "loop",
					SizeMiB: &sbSize,
					Count:   &sbCount,
				},
			}},
		}}

	result := new(params.ErrorResults)
	results := params.ErrorResults{
		Results: []params.ErrorResult{
			{
				Error: &params.Error{Message: "test error1", Code: params.CodeNotFound},
			},
		},
	}
	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockFacadeCaller.EXPECT().FacadeCall(context.Background(), "UpdateApplicationStorage", args, result).DoAndReturn(
		func(_ context.Context, _ string, _ any, result any) error {
			reflect.ValueOf(result).Elem().Set(reflect.ValueOf(results))
			return nil
		})

	applicationStorageUpdate := application.ApplicationStorageUpdate{
		ApplicationTag: names.NewApplicationTag("storage-block"), StorageConstraints: map[string]storage.Directive{
			"storage-block": {
				Pool:  "loop",
				Size:  uint64(5),
				Count: uint64(1),
			},
		},
	}

	client := application.NewClientFromCaller(mockFacadeCaller)
	err := client.UpdateApplicationStorage(applicationStorageUpdate)

	c.Assert(err, tc.NotNil)
	c.Assert(err.Error(), tc.DeepEquals, "test error1")
}

func (s *applicationSuite) TestGetApplicationStorageDirectivesSuccess(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	expectedArgs := params.ApplicationStorageDirectivesArgs{
		Args: []params.ApplicationStorageDirectivesQuery{
			{ApplicationName: "kafka"},
		},
	}
	wireResults := params.ApplicationStorageDirectivesResults{
		Results: []params.ApplicationStorageDirectivesResult{
			{
				Directives: []params.ApplicationStorageDirective{
					{
						Name:    "archive",
						Pool:    "my-loop",
						SizeMiB: 1024,
						Count:   0,
					},
					{
						Name:    "logs",
						Pool:    "legacy_pool",
						SizeMiB: 2048,
						Count:   2,
					},
				},
			},
		},
	}

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(23)

	mockFacadeCaller.EXPECT().FacadeCall(
		gomock.Any(),
		"GetApplicationStorageDirectives",
		expectedArgs,
		new(params.ApplicationStorageDirectivesResults),
	).DoAndReturn(func(_ context.Context, _ string, reqParams, resp any) error {
		// Round-trip both request and response through the RPC JSON codec.
		reqData, err := json.Marshal(reqParams, jsoncodec.Options())
		c.Assert(err, tc.ErrorIsNil)
		var decodedReq params.ApplicationStorageDirectivesArgs
		c.Assert(json.Unmarshal(reqData, &decodedReq, jsoncodec.Options()), tc.ErrorIsNil)
		c.Check(decodedReq, tc.DeepEquals, expectedArgs)

		respData, err := json.Marshal(wireResults, jsoncodec.Options())
		c.Assert(err, tc.ErrorIsNil)
		return json.Unmarshal(respData, resp, jsoncodec.Options())
	})

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	directives, err := client.GetApplicationStorageDirectives(c.Context(), "kafka")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(directives, tc.DeepEquals, []application.ApplicationStorageDirective{
		{
			Name:    "archive",
			Pool:    "my-loop",
			SizeMiB: 1024,
			Count:   0,
		},
		{
			Name:    "logs",
			Pool:    "legacy_pool",
			SizeMiB: 2048,
			Count:   2,
		},
	})
}

func (s *applicationSuite) TestGetApplicationStorageDirectivesEmpty(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(23)
	mockFacadeCaller.EXPECT().FacadeCall(
		gomock.Any(),
		"GetApplicationStorageDirectives",
		params.ApplicationStorageDirectivesArgs{
			Args: []params.ApplicationStorageDirectivesQuery{
				{ApplicationName: "ubuntu"},
			},
		},
		new(params.ApplicationStorageDirectivesResults),
	).DoAndReturn(func(_ context.Context, _ string, _, resp any) error {
		respData, err := json.Marshal(params.ApplicationStorageDirectivesResults{
			Results: []params.ApplicationStorageDirectivesResult{{}},
		}, jsoncodec.Options())
		c.Assert(err, tc.ErrorIsNil)
		return json.Unmarshal(respData, resp, jsoncodec.Options())
	})

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	directives, err := client.GetApplicationStorageDirectives(c.Context(), "ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(directives, tc.DeepEquals, []application.ApplicationStorageDirective{})
}

func (s *applicationSuite) TestGetApplicationStorageDirectiveByNameSuccess(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	expectedArgs := params.ApplicationStorageDirectivesArgs{
		Args: []params.ApplicationStorageDirectivesQuery{
			{
				ApplicationName: "kafka",
				StorageName:     "archive",
			},
		},
	}

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(23)
	mockFacadeCaller.EXPECT().FacadeCall(
		gomock.Any(),
		"GetApplicationStorageDirectives",
		expectedArgs,
		new(params.ApplicationStorageDirectivesResults),
	).DoAndReturn(func(_ context.Context, _ string, _, resp any) error {
		respData, err := json.Marshal(params.ApplicationStorageDirectivesResults{
			Results: []params.ApplicationStorageDirectivesResult{
				{
					Directives: []params.ApplicationStorageDirective{
						{
							Name:    "archive",
							Pool:    "my-loop",
							SizeMiB: 512,
							Count:   0,
						},
					},
				},
			},
		}, jsoncodec.Options())
		c.Assert(err, tc.ErrorIsNil)
		return json.Unmarshal(respData, resp, jsoncodec.Options())
	})

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade
	directive, err := client.GetApplicationStorageDirectiveByName(
		c.Context(), "kafka", "archive",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(directive, tc.DeepEquals, application.ApplicationStorageDirective{
		Name:    "archive",
		Pool:    "my-loop",
		SizeMiB: 512,
		Count:   0,
	})
}

func (s *applicationSuite) TestGetApplicationStorageDirectivesUnsupportedController(c *tc.C) {
	for _, version := range []int{0, 21, 22} {
		ctrl := gomock.NewController(c)

		mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
		mockClientFacade := mocks.NewMockClientFacade(ctrl)
		mockClientFacade.EXPECT().BestAPIVersion().Return(version).Times(2)

		client := application.NewClientFromCaller(mockFacadeCaller)
		client.ClientFacade = mockClientFacade

		_, err := client.GetApplicationStorageDirectives(c.Context(), "kafka")
		c.Check(err, tc.ErrorIs, errors.NotSupported)

		_, err = client.GetApplicationStorageDirectiveByName(
			c.Context(), "kafka", "logs",
		)
		c.Check(err, tc.ErrorIs, errors.NotSupported)

		ctrl.Finish()
	}
}

func (s *applicationSuite) TestGetApplicationStorageDirectivesValidation(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
	mockClientFacade := mocks.NewMockClientFacade(ctrl)
	mockClientFacade.EXPECT().BestAPIVersion().Return(23).AnyTimes()

	client := application.NewClientFromCaller(mockFacadeCaller)
	client.ClientFacade = mockClientFacade

	_, err := client.GetApplicationStorageDirectives(c.Context(), "INVALID_APP!")
	c.Check(err, tc.ErrorIs, errors.NotValid)

	_, err = client.GetApplicationStorageDirectiveByName(
		c.Context(), "INVALID_APP!", "logs",
	)
	c.Check(err, tc.ErrorIs, errors.NotValid)

	_, err = client.GetApplicationStorageDirectiveByName(
		c.Context(), "kafka", "INVALID/STORAGE",
	)
	c.Check(err, tc.ErrorIs, errors.NotValid)
}

func (s *applicationSuite) TestGetApplicationStorageDirectivesErrors(c *tc.C) {
	tcs := []struct {
		name       string
		callErr    error
		itemErr    *params.Error
		directives []params.ApplicationStorageDirective
		expectErr  error
	}{
		{
			name: "unauthorized rpc error",
			callErr: &params.Error{
				Code:    params.CodeUnauthorized,
				Message: "permission denied",
			},
			expectErr: errors.Unauthorized,
		},
		{
			name: "application or directive not found",
			itemErr: &params.Error{
				Code:    params.CodeNotFound,
				Message: `application "kafka" not found`,
			},
			expectErr: errors.NotFound,
		},
		{
			name: "invalid wire directive name",
			directives: []params.ApplicationStorageDirective{
				{Name: "BAD/NAME", Pool: "loop", SizeMiB: 10, Count: 1},
			},
			expectErr: errors.NotValid,
		},
		{
			name: "empty wire pool name",
			directives: []params.ApplicationStorageDirective{
				{Name: "logs", Pool: "", SizeMiB: 10, Count: 1},
			},
			expectErr: errors.NotValid,
		},
	}

	for _, test := range tcs {
		c.Logf("case: %s", test.name)
		ctrl := gomock.NewController(c)

		mockFacadeCaller := mocks.NewMockFacadeCaller(ctrl)
		mockClientFacade := mocks.NewMockClientFacade(ctrl)
		mockClientFacade.EXPECT().BestAPIVersion().Return(23)
		mockFacadeCaller.EXPECT().FacadeCall(
			gomock.Any(),
			"GetApplicationStorageDirectives",
			gomock.Any(),
			new(params.ApplicationStorageDirectivesResults),
		).DoAndReturn(func(_ context.Context, _ string, _, resp any) error {
			if test.callErr != nil {
				return test.callErr
			}
			out := params.ApplicationStorageDirectivesResults{
				Results: []params.ApplicationStorageDirectivesResult{
					{
						Directives: test.directives,
						Error:      test.itemErr,
					},
				},
			}
			reflect.ValueOf(resp).Elem().Set(reflect.ValueOf(out))
			return nil
		})

		client := application.NewClientFromCaller(mockFacadeCaller)
		client.ClientFacade = mockClientFacade
		_, err := client.GetApplicationStorageDirectives(c.Context(), "kafka")
		c.Check(err, tc.ErrorIs, test.expectErr)

		ctrl.Finish()
	}
}
