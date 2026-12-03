// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"fmt"

	"github.com/juju/description/v11"
	"github.com/juju/errors"
	"github.com/juju/mgo/v3/txn"
	"github.com/juju/names/v5"
	jc "github.com/juju/testing/checkers"
	"github.com/juju/utils/v3"
	"go.uber.org/mock/gomock"
	gc "gopkg.in/check.v1"

	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/environs/config"
)

type MigrationImportTasksSuite struct{}

var _ = gc.Suite(&MigrationImportTasksSuite{})

func (s *MigrationImportTasksSuite) TestImportApplicationOffers(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	offerUUID, err := utils.NewUUID()
	c.Assert(err, jc.ErrorIsNil)
	offerUUID2, err := utils.NewUUID()
	c.Assert(err, jc.ErrorIsNil)

	runner := ImportApplicationOfferRunner{
		OfferUUID: offerUUID.String(),
		model:     NewMockApplicationOfferInput(ctrl),
		runner:    NewMockTransactionRunner(ctrl),
	}

	entity := s.applicationOffer(ctrl)
	offerDoc := applicationOfferDoc{
		DocID:                  fmt.Sprintf("%s:%s", offerUUID.String(), "offer-name-foo"),
		OfferUUID:              offerUUID.String(),
		OfferName:              "offer-name-foo",
		ApplicationName:        "foo",
		ApplicationDescription: "foo app description",
		Endpoints: map[string]string{
			"db": "db",
		},
	}
	secondOfferDoc := offerDoc
	secondOfferDoc.DocID = fmt.Sprintf("%s:%s", offerUUID2.String(), "second-offer")
	secondOfferDoc.OfferUUID = offerUUID2.String()
	secondOfferDoc.OfferName = "second-offer"

	entity.EXPECT().ApplicationName().Return(offerDoc.ApplicationName).Times(2)
	runner.Add(runner.applicationOffers(entity, entity))
	runner.Add(runner.docID(offerDoc.OfferName, offerDoc.DocID))
	runner.Add(runner.docID(secondOfferDoc.OfferName, secondOfferDoc.DocID))
	runner.Add(runner.applicationOfferDoc(offerDoc, entity))
	runner.Add(runner.applicationOfferDoc(secondOfferDoc, entity))

	refOp := txn.Op{
		Assert: txn.DocMissing,
	}
	runner.Add(runner.applicationOffersRefOp(refOp, 2))

	entity.EXPECT().ACL().Return(map[string]string{"fred": "consume"}).Times(2)
	permissionOp := createPermissionOp(applicationOfferKey(
		offerUUID.String()), userGlobalKey(userAccessID(names.NewUserTag("fred"))), permission.ConsumeAccess)
	permissionOp2 := createPermissionOp(applicationOfferKey(
		offerUUID2.String()), userGlobalKey(userAccessID(names.NewUserTag("fred"))), permission.ConsumeAccess)

	runner.Add(runner.transaction([]applicationOfferDoc{offerDoc, secondOfferDoc}, []txn.Op{permissionOp, permissionOp2}, refOp))

	err = runner.Run(ctrl)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportApplicationOffersTransactionFailure(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	offerUUID, err := utils.NewUUID()
	c.Assert(err, jc.ErrorIsNil)

	runner := ImportApplicationOfferRunner{
		OfferUUID: offerUUID.String(),
		model:     NewMockApplicationOfferInput(ctrl),
		runner:    NewMockTransactionRunner(ctrl),
	}

	entity := s.applicationOffer(ctrl)
	offerDoc := applicationOfferDoc{
		DocID:                  fmt.Sprintf("%s:%s", offerUUID.String(), "offer-name-foo"),
		OfferUUID:              offerUUID.String(),
		OfferName:              "offer-name-foo",
		ApplicationName:        "foo",
		ApplicationDescription: "foo app description",
		Endpoints: map[string]string{
			"db": "db",
		},
	}

	entity.EXPECT().ACL().Return(map[string]string{})
	entity.EXPECT().ApplicationName().Return(offerDoc.ApplicationName)
	runner.Add(runner.applicationOffers(entity))
	runner.Add(runner.applicationOfferDoc(offerDoc, entity))
	runner.Add(runner.docID(offerDoc.OfferName, offerDoc.DocID))

	refOp := txn.Op{
		Assert: txn.DocMissing,
	}
	runner.Add(runner.applicationOffersRefOp(refOp, 1))
	runner.Add(runner.transactionWithError(errors.New("fail")))

	err = runner.Run(ctrl)
	c.Assert(err, gc.ErrorMatches, "fail")
}

type ImportApplicationOfferRunner struct {
	OfferUUID string
	model     *MockApplicationOfferInput
	runner    *MockTransactionRunner
	ops       []func(*gomock.Controller)
}

func (s *ImportApplicationOfferRunner) Add(fn func(*gomock.Controller)) {
	s.ops = append(s.ops, fn)
}

func (s *ImportApplicationOfferRunner) Run(ctrl *gomock.Controller) error {
	for _, v := range s.ops {
		v(ctrl)
	}

	m := ImportApplicationOffer{}
	return m.Execute(s.model, s.runner)
}

func (s *ImportApplicationOfferRunner) applicationOffers(entities ...description.ApplicationOffer) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		s.model.EXPECT().Offers().Return(entities)
	}
}

func (s *ImportApplicationOfferRunner) applicationOfferDoc(offerDoc applicationOfferDoc, entity description.ApplicationOffer) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		s.model.EXPECT().MakeApplicationOfferDoc(entity).Return(offerDoc, nil)
	}
}

func (s *ImportApplicationOfferRunner) applicationOffersRefOp(op txn.Op, cnt int) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		s.model.EXPECT().MakeApplicationOffersRefOp("foo", cnt).Return(op, nil)
	}
}

func (s *MigrationImportTasksSuite) applicationOffer(ctrl *gomock.Controller) *MockApplicationOffer {
	return NewMockApplicationOffer(ctrl)
}

func (s *ImportApplicationOfferRunner) docID(offerName, docID string) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		s.model.EXPECT().DocID(offerName).Return(docID)
	}
}

func (s *ImportApplicationOfferRunner) transaction(offerDocs []applicationOfferDoc, permissionOps []txn.Op, ops ...txn.Op) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		useOps := make([]txn.Op, 0)

		for i, doc := range offerDocs {
			useOps = append(useOps, []txn.Op{
				{
					C:      applicationOffersC,
					Id:     doc.DocID,
					Assert: txn.DocMissing,
					Insert: doc,
				},
				permissionOps[i],
			}...)
		}
		useOps = append(useOps, ops...)

		s.runner.EXPECT().RunTransaction(useOps).Return(nil)
	}
}

func (s *ImportApplicationOfferRunner) transactionWithError(err error) func(ctrl *gomock.Controller) {
	return func(ctrl *gomock.Controller) {
		s.runner.EXPECT().RunTransaction(gomock.Any()).Return(err)
	}
}

func (s *MigrationImportTasksSuite) TestImportRemoteApplications(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	status := s.status(ctrl)

	entity0 := s.remoteApplication(ctrl, status)
	entities := []description.RemoteApplication{
		entity0,
	}

	appDoc := &remoteApplicationDoc{
		Name:      "remote-application",
		URL:       "me/model.rainbow",
		OfferUUID: "offer-uuid",
		Endpoints: []remoteEndpointDoc{
			{Name: "db", Interface: "mysql"},
			{Name: "db-admin", Interface: "mysql-root"},
		},
		Spaces: []remoteSpaceDoc{
			{CloudType: "ec2"},
		},
	}
	statusDoc := statusDoc{}
	statusOp := txn.Op{}

	model := NewMockRemoteApplicationsInput(ctrl)
	model.EXPECT().RemoteApplications().Return(entities)
	model.EXPECT().MakeRemoteApplicationDoc(entity0).Return(appDoc)
	model.EXPECT().NewRemoteApplication(appDoc).Return(&RemoteApplication{
		doc: *appDoc,
	})
	model.EXPECT().MakeStatusDoc(status).Return(statusDoc)
	model.EXPECT().MakeStatusOp("c#remote-application", statusDoc).Return(statusOp)
	model.EXPECT().DocID("remote-application").Return("c#remote-application")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      applicationsC,
			Id:     "remote-application",
			Assert: txn.DocMissing,
		},
		{
			C:      remoteApplicationsC,
			Id:     "c#remote-application",
			Assert: txn.DocMissing,
			Insert: appDoc,
		},
		statusOp,
	}).Return(nil)

	m := ImportRemoteApplications{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

// A Remote Application with a missing status field is a valid remote
// application and should be correctly imported.
func (s *MigrationImportTasksSuite) TestImportRemoteApplicationsWithMissingStatusField(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.remoteApplication(ctrl, nil)

	entities := []description.RemoteApplication{
		entity0,
	}

	appDoc := &remoteApplicationDoc{
		Name:      "remote-application",
		URL:       "me/model.rainbow",
		OfferUUID: "offer-uuid",
		Endpoints: []remoteEndpointDoc{
			{Name: "db", Interface: "mysql"},
			{Name: "db-admin", Interface: "mysql-root"},
		},
		Spaces: []remoteSpaceDoc{
			{CloudType: "ec2"},
		},
	}

	model := NewMockRemoteApplicationsInput(ctrl)
	model.EXPECT().RemoteApplications().Return(entities)
	model.EXPECT().MakeRemoteApplicationDoc(entity0).Return(appDoc)
	model.EXPECT().NewRemoteApplication(appDoc).Return(&RemoteApplication{
		doc: *appDoc,
	})
	model.EXPECT().DocID("remote-application").Return("c#remote-application")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      applicationsC,
			Id:     "remote-application",
			Assert: txn.DocMissing,
		},
		{
			C:      remoteApplicationsC,
			Id:     "c#remote-application",
			Assert: txn.DocMissing,
			Insert: appDoc,
		},
	}).Return(nil)

	m := ImportRemoteApplications{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) remoteApplication(ctrl *gomock.Controller, status description.Status) description.RemoteApplication {
	entity := NewMockRemoteApplication(ctrl)
	entity.EXPECT().Status().Return(status)
	return entity
}

func (s *MigrationImportTasksSuite) status(ctrl *gomock.Controller) description.Status {
	entity := NewMockStatus(ctrl)
	return entity
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntities(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.remoteEntity(ctrl, "application-app2", "xxx-yyy-ccc")
	entity1 := s.remoteEntity(ctrl, "applicationoffer-offer3", "aaa-bbb-zzz")

	entities := []description.RemoteEntity{
		entity0,
		entity1,
	}

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return(entities)
	model.EXPECT().OfferUUIDForApp("app2").Return("uuid2", nil)
	model.EXPECT().OfferUUID("offer3").Return("uuid3", true)
	model.EXPECT().DocID("applicationoffer-uuid2").Return("doc-uuid2")
	model.EXPECT().DocID("applicationoffer-uuid3").Return("doc-uuid3")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-uuid2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-uuid2",
				Token: "xxx-yyy-ccc",
			},
		},
		{
			C:      remoteEntitiesC,
			Id:     "doc-uuid3",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-uuid3",
				Token: "aaa-bbb-zzz",
			},
		},
	}).Return(nil)

	model.EXPECT().ConsumingApplicationNames().Return(nil)
	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesKeepsApplicationAndOfferIDsDistinct(c *gc.C) {
	// The two-pass design in Execute makes this result order-independent,
	// so try both orderings of the offer and application entities.
	for i, offerFirst := range []bool{false, true} {
		c.Logf("test %d: offer entity first = %v", i, offerFirst)
		ctrl := gomock.NewController(c)

		offerUUID := utils.MustNewUUID().String()
		applicationEntity := s.remoteEntity(ctrl, "application-app2", "application-token")
		offerEntity := s.remoteEntity(ctrl, "applicationoffer-"+offerUUID, "offer-token")

		entities := []description.RemoteEntity{applicationEntity, offerEntity}
		ops := []txn.Op{
			{
				C:      remoteEntitiesC,
				Id:     "doc-application-app2",
				Assert: txn.DocMissing,
				Insert: &remoteEntityDoc{
					DocID: "doc-application-app2",
					Token: "application-token",
				},
			},
			{
				C:      remoteEntitiesC,
				Id:     "doc-applicationoffer",
				Assert: txn.DocMissing,
				Insert: &remoteEntityDoc{
					DocID: "doc-applicationoffer",
					Token: "offer-token",
				},
			},
		}
		if offerFirst {
			entities = []description.RemoteEntity{offerEntity, applicationEntity}
			ops = []txn.Op{ops[1], ops[0]}
		}

		model := NewMockRemoteEntitiesInput(ctrl)
		model.EXPECT().RemoteEntities().Return(entities)
		model.EXPECT().OfferUUIDForApp("app2").Return(offerUUID, nil)
		model.EXPECT().DocID("application-app2").Return("doc-application-app2")
		model.EXPECT().DocID("applicationoffer-" + offerUUID).Return("doc-applicationoffer")
		model.EXPECT().ConsumingApplicationNames().Return(nil)

		runner := NewMockTransactionRunner(ctrl)
		runner.EXPECT().RunTransaction(ops).Return(nil)

		m := ImportRemoteEntities{}
		err := m.Execute(model, runner)
		c.Check(err, jc.ErrorIsNil)
		ctrl.Finish()
	}
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesKeepsBothWhenOfferPresentAndConsuming(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// app2 both consumes a remote offer (consumingApplications) and has
	// its own offer already consumed by someone else (offerTagsPresent):
	// both guards apply to the same import simultaneously.
	offerUUID := utils.MustNewUUID().String()
	applicationEntity := s.remoteEntity(ctrl, "application-app2", "application-token")
	offerEntity := s.remoteEntity(ctrl, "applicationoffer-"+offerUUID, "offer-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{applicationEntity, offerEntity})
	model.EXPECT().DocID("application-app2").Return("doc-application-app2")
	model.EXPECT().DocID("applicationoffer-" + offerUUID).Return("doc-applicationoffer")
	model.EXPECT().ConsumingApplicationNames().Return([]string{"app2"})
	model.EXPECT().OfferUUIDForApp("app2").Return(offerUUID, nil)

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-application-app2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-application-app2",
				Token: "application-token",
			},
		},
		{
			C:      remoteEntitiesC,
			Id:     "doc-applicationoffer",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-applicationoffer",
				Token: "offer-token",
			},
		},
	}).Return(nil)

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesLegacyShapeConvertsSoleApplicationEntity(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// A legacy export holding only "application-app2" for its offer token
	// must still convert it, absent any signal it's a consumption token.
	applicationEntity := s.remoteEntity(ctrl, "application-app2", "offer-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{applicationEntity})
	model.EXPECT().OfferUUIDForApp("app2").Return("uuid2", nil)
	model.EXPECT().DocID("applicationoffer-uuid2").Return("doc-uuid2")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-uuid2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-uuid2",
				Token: "offer-token",
			},
		},
	}).Return(nil)

	model.EXPECT().ConsumingApplicationNames().Return(nil)
	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesLegacyAppWithAmbiguousOfferErrors(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// The same ambiguous-offer error as the applicationoffer-tagged case,
	// but reached through the legacy application-tagged path instead.
	applicationEntity := s.remoteEntity(ctrl, "application-app2", "offer-token")
	lookup := applicationOffersStateShim{
		offersByApplicationName: map[string][]applicationOfferDetails{
			"app2": {
				{name: "offer-z", uuid: "uuid-z"},
				{name: "offer-a", uuid: "uuid-a"},
			},
		},
	}

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{applicationEntity})
	model.EXPECT().OfferUUIDForApp("app2").DoAndReturn(lookup.OfferUUIDForApp)
	model.EXPECT().ConsumingApplicationNames().Return(nil)

	runner := NewMockTransactionRunner(ctrl)
	// No call to RunTransaction when the application name is ambiguous.

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, gc.ErrorMatches,
		`application "app2" has multiple offers: "offer-a" \(uuid-a\), "offer-z" \(uuid-z\)`)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesKeepsConsumptionTokenWhenOfferUnconsumed(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// app2 offers something nobody has consumed (no sibling offer entity),
	// but separately consumes another offer, so relation topology is the
	// only signal that its "application-app2" entity is a consumption token.
	applicationEntity := s.remoteEntity(ctrl, "application-app2", "consumption-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{applicationEntity})
	model.EXPECT().DocID("application-app2").Return("doc-application-app2")
	model.EXPECT().ConsumingApplicationNames().Return([]string{"app2"})
	model.EXPECT().OfferUUIDForApp("app2").Return("uuid2", nil)

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-application-app2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-application-app2",
				Token: "consumption-token",
			},
		},
	}).Return(nil)

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesKeepsConsumptionTokenWithoutOffer(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// app2 consumes a remote offer and has no offer of its own: it keeps its
	// application-tagged entity id with no error when OfferUUIDForApp returns
	// NotFound.
	applicationEntity := s.remoteEntity(ctrl, "application-app2", "consumption-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{applicationEntity})
	model.EXPECT().DocID("application-app2").Return("doc-application-app2")
	model.EXPECT().ConsumingApplicationNames().Return([]string{"app2"})
	model.EXPECT().OfferUUIDForApp("app2").Return("", errors.NotFoundf("offer for app %q", "app2"))

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-application-app2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-application-app2",
				Token: "consumption-token",
			},
		},
	}).Return(nil)

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesDuplicateOfferResolutionErrors(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	offerUUID := utils.MustNewUUID().String()
	// Two entities for the same offer, spelled differently: one by offer
	// name, one by offer UUID. Both resolve to the same canonical tag.
	nameSpelledEntity := s.remoteEntity(ctrl, "applicationoffer-my-offer", "name-token")
	uuidSpelledEntity := s.remoteEntity(ctrl, "applicationoffer-"+offerUUID, "uuid-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{nameSpelledEntity, uuidSpelledEntity})
	model.EXPECT().OfferUUID("my-offer").Return(offerUUID, true)

	runner := NewMockTransactionRunner(ctrl)
	// No call to RunTransaction: the duplicate is caught before any ops
	// are built.

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, gc.ErrorMatches,
		`remote entities "applicationoffer-my-offer" and "applicationoffer-`+offerUUID+`" both resolve to offer "applicationoffer-`+offerUUID+`"`)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesPreservesConsumerProxyEntity(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// A consumer-proxy entity represents a remote consumer of one of this
	// model's own offers. Its tag names the proxy, not a local application,
	// so it must pass through unchanged without ever calling OfferUUIDForApp.
	proxyEntity := s.remoteEntity(ctrl, "application-remote-aabbccddeeff00112233445566778899", "proxy-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{proxyEntity})
	model.EXPECT().DocID("application-remote-aabbccddeeff00112233445566778899").Return("doc-proxy")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-proxy",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-proxy",
				Token: "proxy-token",
			},
		},
	}).Return(nil)

	model.EXPECT().ConsumingApplicationNames().Return(nil)
	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesOfferPresenceIsScopedPerApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// app1 has a distinct offer entity and is kept unchanged; app2's legacy
	// entity is for a *different* offer and must still convert -- presence
	// is checked per offer UUID, not as a single global flag.
	uuid1 := utils.MustNewUUID().String()
	app1Entity := s.remoteEntity(ctrl, "application-app1", "app1-consumption-token")
	offer1Entity := s.remoteEntity(ctrl, "applicationoffer-"+uuid1, "app1-offer-token")
	app2Entity := s.remoteEntity(ctrl, "application-app2", "app2-legacy-offer-token")

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{
		app1Entity,
		offer1Entity,
		app2Entity,
	})
	model.EXPECT().OfferUUIDForApp("app1").Return(uuid1, nil)
	model.EXPECT().OfferUUIDForApp("app2").Return("uuid2", nil)
	model.EXPECT().DocID("application-app1").Return("doc-application-app1")
	model.EXPECT().DocID("applicationoffer-" + uuid1).Return("doc-offer1")
	model.EXPECT().DocID("applicationoffer-uuid2").Return("doc-offer2")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-application-app1",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-application-app1",
				Token: "app1-consumption-token",
			},
		},
		{
			C:      remoteEntitiesC,
			Id:     "doc-offer1",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-offer1",
				Token: "app1-offer-token",
			},
		},
		{
			C:      remoteEntitiesC,
			Id:     "doc-offer2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-offer2",
				Token: "app2-legacy-offer-token",
			},
		},
	}).Return(nil)

	model.EXPECT().ConsumingApplicationNames().Return(nil)
	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesApplicationOfferResolution(c *gc.C) {
	offerUUID := utils.MustNewUUID().String()
	for i, test := range []struct {
		about     string
		id        string
		setup     func(model *MockRemoteEntitiesInput)
		wantDocID string // ignored when wantErr is set
		wantErr   string
	}{{
		about:     "suffix is already a valid offer UUID",
		id:        "applicationoffer-" + offerUUID,
		setup:     func(*MockRemoteEntitiesInput) {},
		wantDocID: "applicationoffer-" + offerUUID,
	}, {
		about: "suffix resolves via the offered application's name",
		id:    "applicationoffer-app2",
		setup: func(model *MockRemoteEntitiesInput) {
			lookup := applicationOffersStateShim{
				offersByApplicationName: map[string][]applicationOfferDetails{
					"app2": {{name: "offer2", uuid: "uuid2"}},
				},
			}
			model.EXPECT().OfferUUID("app2").Return("", false)
			model.EXPECT().OfferUUIDForApp("app2").DoAndReturn(lookup.OfferUUIDForApp)
		},
		wantDocID: "applicationoffer-uuid2",
	}, {
		about: "an offer name takes precedence over the application name",
		id:    "applicationoffer-shared-name",
		setup: func(model *MockRemoteEntitiesInput) {
			model.EXPECT().OfferUUID("shared-name").Return("offer-uuid", true)
		},
		wantDocID: "applicationoffer-offer-uuid",
	}, {
		about: "an ambiguous application name is a hard error",
		id:    "applicationoffer-app2",
		setup: func(model *MockRemoteEntitiesInput) {
			lookup := applicationOffersStateShim{
				offersByApplicationName: map[string][]applicationOfferDetails{
					"app2": {
						{name: "offer-z", uuid: "uuid-z"},
						{name: "offer-a", uuid: "uuid-a"},
					},
				},
			}
			model.EXPECT().OfferUUID("app2").Return("", false)
			model.EXPECT().OfferUUIDForApp("app2").DoAndReturn(lookup.OfferUUIDForApp)
		},
		wantErr: `application "app2" has multiple offers: "offer-a" \(uuid-a\), "offer-z" \(uuid-z\)`,
	}, {
		about: "an unresolvable suffix is a hard error",
		id:    "applicationoffer-missing",
		setup: func(model *MockRemoteEntitiesInput) {
			model.EXPECT().OfferUUID("missing").Return("", false)
			model.EXPECT().OfferUUIDForApp("missing").Return(
				"", errors.NotFoundf("offer for app %q", "missing"))
		},
		wantErr: `offer for app "missing" not found`,
	}} {
		c.Logf("test %d: %s", i, test.about)
		c.Assert(
			test.wantErr != "" || test.wantDocID != "", jc.IsTrue,
			gc.Commentf("test case must set either wantErr or wantDocID"),
		)
		ctrl := gomock.NewController(c)

		entity := s.remoteEntity(ctrl, test.id, "xxx-yyy-ccc")
		model := NewMockRemoteEntitiesInput(ctrl)
		model.EXPECT().RemoteEntities().Return([]description.RemoteEntity{entity})
		test.setup(model)

		runner := NewMockTransactionRunner(ctrl)
		// No call to RunTransaction or ConsumingApplicationNames when
		// resolution itself errors out (Execute returns before either).
		if test.wantErr == "" {
			docID := "doc-" + test.wantDocID
			model.EXPECT().DocID(test.wantDocID).Return(docID)
			runner.EXPECT().RunTransaction([]txn.Op{{
				C:      remoteEntitiesC,
				Id:     docID,
				Assert: txn.DocMissing,
				Insert: &remoteEntityDoc{DocID: docID, Token: "xxx-yyy-ccc"},
			}}).Return(nil)
			model.EXPECT().ConsumingApplicationNames().Return(nil)
		}

		m := ImportRemoteEntities{}
		err := m.Execute(model, runner)
		if test.wantErr != "" {
			c.Check(err, gc.ErrorMatches, test.wantErr)
		} else {
			c.Check(err, jc.ErrorIsNil)
		}
		ctrl.Finish()
	}
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesWithNoEntities(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entities := []description.RemoteEntity{}

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return(entities)

	runner := NewMockTransactionRunner(ctrl)
	// No call to RunTransaction if there are no operations.

	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRemoteEntitiesWithTransactionRunnerReturnsError(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.remoteEntity(ctrl, "application-uuid2", "xxx-yyy-ccc")

	entities := []description.RemoteEntity{
		entity0,
	}

	model := NewMockRemoteEntitiesInput(ctrl)
	model.EXPECT().RemoteEntities().Return(entities)
	model.EXPECT().OfferUUIDForApp("uuid2").Return("offeruuid2", nil)
	model.EXPECT().DocID("applicationoffer-offeruuid2").Return("doc-uuid2")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      remoteEntitiesC,
			Id:     "doc-uuid2",
			Assert: txn.DocMissing,
			Insert: &remoteEntityDoc{
				DocID: "doc-uuid2",
				Token: "xxx-yyy-ccc",
			},
		},
	}).Return(errors.New("fail"))

	model.EXPECT().ConsumingApplicationNames().Return(nil)
	m := ImportRemoteEntities{}
	err := m.Execute(model, runner)
	c.Assert(err, gc.ErrorMatches, "fail")
}

func (s *MigrationImportTasksSuite) remoteEntity(ctrl *gomock.Controller, id, token string) *MockRemoteEntity {
	entity := NewMockRemoteEntity(ctrl)
	entity.EXPECT().ID().Return(id).AnyTimes()
	entity.EXPECT().Token().Return(token).AnyTimes()
	return entity
}

func (s *MigrationImportTasksSuite) TestConsumingApplicationNames(c *gc.C) {
	for i, test := range []struct {
		about  string
		setup  func(model description.Model)
		expect []string
	}{{
		about: "no applications",
	}, {
		about: "no remote applications",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("consumer"),
			})
		},
	}, {
		about: "only consumer-proxy remote applications",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("proxy-consumer"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag:             names.NewApplicationTag("remote-proxy"),
				IsConsumerProxy: true,
			})
			proxyRelation := model.AddRelation(description.RelationArgs{})
			proxyRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "proxy-consumer",
			})
			proxyRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-proxy",
			})
		},
	}, {
		about: "excludes consumer proxies, includes genuine consumers",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("consumer"),
			})
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("proxy-consumer"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag:             names.NewApplicationTag("remote-proxy"),
				IsConsumerProxy: true,
			})

			offerRelation := model.AddRelation(description.RelationArgs{})
			offerRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "consumer",
			})
			offerRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-offer",
			})

			proxyRelation := model.AddRelation(description.RelationArgs{})
			proxyRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "proxy-consumer",
			})
			proxyRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-proxy",
			})
		},
		expect: []string{"consumer"},
	}, {
		about: "purely local relation ignored even when remote offer exists",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("app-a"),
			})
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("app-b"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer"),
			})
			localRelation := model.AddRelation(description.RelationArgs{})
			localRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "app-a",
			})
			localRelation.AddEndpoint(description.EndpointArgs{
				ApplicationName: "app-b",
			})
		},
	}, {
		about: "relation with no local endpoints ignored",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("unused"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer"),
			})
			remoteOnly := model.AddRelation(description.RelationArgs{})
			remoteOnly.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-offer",
			})
		},
	}, {
		about: "relation with multiple local endpoints reports all of them in source order",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("first"),
			})
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("second"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer"),
			})
			rel := model.AddRelation(description.RelationArgs{})
			rel.AddEndpoint(description.EndpointArgs{
				ApplicationName: "second",
			})
			rel.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-offer",
			})
			rel.AddEndpoint(description.EndpointArgs{
				ApplicationName: "first",
			})
		},
		expect: []string{"first", "second"},
	}, {
		about: "application consuming multiple remote offers is reported once",
		setup: func(model description.Model) {
			model.AddApplication(description.ApplicationArgs{
				Tag: names.NewApplicationTag("consumer"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer-1"),
			})
			model.AddRemoteApplication(description.RemoteApplicationArgs{
				Tag: names.NewApplicationTag("remote-offer-2"),
			})

			rel1 := model.AddRelation(description.RelationArgs{})
			rel1.AddEndpoint(description.EndpointArgs{
				ApplicationName: "consumer",
			})
			rel1.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-offer-1",
			})

			rel2 := model.AddRelation(description.RelationArgs{})
			rel2.AddEndpoint(description.EndpointArgs{
				ApplicationName: "consumer",
			})
			rel2.AddEndpoint(description.EndpointArgs{
				ApplicationName: "remote-offer-2",
			})
		},
		expect: []string{"consumer"},
	}} {
		c.Logf("test %d: %s", i, test.about)
		model := description.NewModel(description.ModelArgs{})
		if test.setup != nil {
			test.setup(model)
		}
		c.Check(consumingApplicationNames(model), jc.DeepEquals, test.expect)
	}
}

func (s *MigrationImportTasksSuite) TestImportRelationNetworks(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.relationNetwork(ctrl, "ctrl-uuid-2", "xxx-yyy-ccc", []string{"10.0.1.0/16"})
	entity1 := s.relationNetwork(ctrl, "ctrl-uuid-3", "aaa-bbb-zzz", []string{"10.0.0.1/24"})

	entities := []description.RelationNetwork{
		entity0,
		entity1,
	}

	model := NewMockRelationNetworksInput(ctrl)
	model.EXPECT().RelationNetworks().Return(entities)
	model.EXPECT().DocID("ctrl-uuid-2").Return("ctrl-uuid-2")
	model.EXPECT().DocID("ctrl-uuid-3").Return("ctrl-uuid-3")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      relationNetworksC,
			Id:     "ctrl-uuid-2",
			Assert: txn.DocMissing,
			Insert: relationNetworksDoc{
				Id:          "ctrl-uuid-2",
				RelationKey: "xxx-yyy-ccc",
				CIDRS:       []string{"10.0.1.0/16"},
			},
		},
		{
			C:      relationNetworksC,
			Id:     "ctrl-uuid-3",
			Assert: txn.DocMissing,
			Insert: relationNetworksDoc{
				Id:          "ctrl-uuid-3",
				RelationKey: "aaa-bbb-zzz",
				CIDRS:       []string{"10.0.0.1/24"},
			},
		},
	}).Return(nil)

	m := ImportRelationNetworks{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRelationNetworksWithNoEntities(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entities := []description.RelationNetwork{}

	model := NewMockRelationNetworksInput(ctrl)
	model.EXPECT().RelationNetworks().Return(entities)

	runner := NewMockTransactionRunner(ctrl)
	// No call to RunTransaction if there are no operations.

	m := ImportRelationNetworks{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportRelationNetworksWithTransactionRunnerReturnsError(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.relationNetwork(ctrl, "ctrl-uuid-2", "xxx-yyy-ccc", []string{"10.0.1.0/16"})

	entities := []description.RelationNetwork{
		entity0,
	}

	model := NewMockRelationNetworksInput(ctrl)
	model.EXPECT().RelationNetworks().Return(entities)
	model.EXPECT().DocID("ctrl-uuid-2").Return("ctrl-uuid-2")

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      relationNetworksC,
			Id:     "ctrl-uuid-2",
			Assert: txn.DocMissing,
			Insert: relationNetworksDoc{
				Id:          "ctrl-uuid-2",
				RelationKey: "xxx-yyy-ccc",
				CIDRS:       []string{"10.0.1.0/16"},
			},
		},
	}).Return(errors.New("fail"))

	m := ImportRelationNetworks{}
	err := m.Execute(model, runner)
	c.Assert(err, gc.ErrorMatches, "fail")
}

func (s *MigrationImportTasksSuite) relationNetwork(ctrl *gomock.Controller, id, key string, cidrs []string) *MockRelationNetwork {
	entity := NewMockRelationNetwork(ctrl)
	entity.EXPECT().ID().Return(id)
	entity.EXPECT().RelationKey().Return(key)
	entity.EXPECT().CIDRS().Return(cidrs)
	return entity
}

func (s *MigrationImportTasksSuite) TestImportExternalControllers(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.externalController(ctrl, "ctrl-uuid-2", "magic", "magic-cert", []string{"10.0.1.1"}, []string{"xxxx-yyyy-zzzz"})
	entity1 := s.externalController(ctrl, "ctrl-uuid-3", "foo", "foo-cert", []string{"10.0.2.24"}, []string{"aaaa-bbbb-cccc"})

	entities := []description.ExternalController{
		entity0,
		entity1,
	}

	doc0 := externalControllerDoc{
		Id:     "ctrl-uuid-2",
		Addrs:  []string{"10.0.1.1"},
		Alias:  "magic",
		CACert: "magic-cert",
		Models: []string{"xxxx-yyyy-zzzz"},
	}
	doc1 := externalControllerDoc{
		Id:     "ctrl-uuid-3",
		Addrs:  []string{"10.0.2.24"},
		Alias:  "foo",
		CACert: "foo-cert",
		Models: []string{"aaaa-bbbb-cccc"},
	}
	ops := []txn.Op{
		{
			C:      externalControllersC,
			Id:     "ctrl-uuid-2",
			Assert: txn.DocMissing,
			Insert: doc0,
		},
		{
			C:      externalControllersC,
			Id:     "ctrl-uuid-3",
			Assert: txn.DocMissing,
			Insert: doc1,
		},
	}

	model := NewMockExternalControllersInput(ctrl)
	model.EXPECT().ExternalControllers().Return(entities)
	gomock.InOrder(
		model.EXPECT().ExternalControllerDoc("ctrl-uuid-2").Return(nil, nil),
		model.EXPECT().MakeExternalControllerOp(doc0, nil).Return(ops[0]),
		model.EXPECT().ExternalControllerDoc("ctrl-uuid-3").Return(nil, nil),
		model.EXPECT().MakeExternalControllerOp(doc1, nil).Return(ops[1]),
	)

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction(ops).Return(nil)

	m := ImportExternalControllers{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportExternalControllersWithNoEntities(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entities := []description.ExternalController{}

	model := NewMockExternalControllersInput(ctrl)
	model.EXPECT().ExternalControllers().Return(entities)

	runner := NewMockTransactionRunner(ctrl)
	// No call to RunTransaction if there are no operations.

	m := ImportExternalControllers{}
	err := m.Execute(model, runner)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportExternalControllersWithTransactionRunnerReturnsError(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.externalController(ctrl, "ctrl-uuid-2", "magic", "magic-cert", []string{"10.0.1.1"}, []string{"xxxx-yyyy-zzzz"})

	entities := []description.ExternalController{
		entity0,
	}

	doc0 := externalControllerDoc{
		Id:     "ctrl-uuid-2",
		Addrs:  []string{"10.0.1.1"},
		Alias:  "magic",
		CACert: "magic-cert",
		Models: []string{"xxxx-yyyy-zzzz"},
	}
	ops := []txn.Op{
		{
			C:      externalControllersC,
			Id:     "ctrl-uuid-2",
			Assert: txn.DocMissing,
			Insert: doc0,
		},
	}

	model := NewMockExternalControllersInput(ctrl)
	model.EXPECT().ExternalControllers().Return(entities)
	model.EXPECT().ExternalControllerDoc("ctrl-uuid-2").Return(nil, nil)
	model.EXPECT().MakeExternalControllerOp(doc0, nil).Return(ops[0])

	runner := NewMockTransactionRunner(ctrl)
	runner.EXPECT().RunTransaction([]txn.Op{
		{
			C:      externalControllersC,
			Id:     "ctrl-uuid-2",
			Assert: txn.DocMissing,
			Insert: externalControllerDoc{
				Id:     "ctrl-uuid-2",
				Addrs:  []string{"10.0.1.1"},
				Alias:  "magic",
				CACert: "magic-cert",
				Models: []string{"xxxx-yyyy-zzzz"},
			},
		},
	}).Return(errors.New("fail"))

	m := ImportExternalControllers{}
	err := m.Execute(model, runner)
	c.Assert(err, gc.ErrorMatches, "fail")
}

func (s *MigrationImportTasksSuite) externalController(ctrl *gomock.Controller, id, alias, caCert string, addrs, models []string) *MockExternalController {
	entity := NewMockExternalController(ctrl)
	entity.EXPECT().ID().Return(names.NewControllerTag(id))
	entity.EXPECT().Alias().Return(alias)
	entity.EXPECT().CACert().Return(caCert)
	entity.EXPECT().Addrs().Return(addrs)
	entity.EXPECT().Models().Return(models)
	return entity
}

func (s *MigrationImportTasksSuite) TestImportFirewallRules(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.firewallRule(ctrl, "ssh", "ssh", []string{"192.168.0.1/24", "192.168.3.0/24"})
	entity1 := s.firewallRule(ctrl, "juju-application-offer", "juju-application-offer", []string{"10.0.0.1/16"})

	entities := []description.FirewallRule{
		entity0,
		entity1,
	}

	modelIn := NewMockFirewallRulesInput(ctrl)
	modelIn.EXPECT().FirewallRules().Return(entities)

	modelOut := NewMockFirewallRulesOutput(ctrl)
	modelOut.EXPECT().UpdateModelConfig(map[string]interface{}{
		config.SSHAllowKey: "192.168.0.1/24,192.168.3.0/24",
	}, nil)
	modelOut.EXPECT().UpdateModelConfig(map[string]interface{}{
		config.SAASIngressAllowKey: "10.0.0.1/16",
	}, nil)

	m := ImportFirewallRules{}
	err := m.Execute(modelIn, modelOut)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportFirewallRulesEmptyJujuApplicationOffer(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.firewallRule(ctrl, "juju-application-offer", "juju-application-offer", []string{})

	entities := []description.FirewallRule{
		entity0,
	}

	model := NewMockFirewallRulesInput(ctrl)
	model.EXPECT().FirewallRules().Return(entities)

	// No call to UpdateModeConfig since juju-application-offer is empty

	m := ImportFirewallRules{}
	err := m.Execute(model, nil)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportFirewallRulesWithNoEntities(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entities := []description.FirewallRule{}

	model := NewMockFirewallRulesInput(ctrl)
	model.EXPECT().FirewallRules().Return(entities)

	// No call to UpdateModeConfig if there are no operations.

	m := ImportFirewallRules{}
	err := m.Execute(model, nil)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *MigrationImportTasksSuite) TestImportFirewallRulesWithTransactionRunnerReturnsError(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	entity0 := s.firewallRule(ctrl, "ssh", "ssh", []string{"192.168.0.1/24"})

	entities := []description.FirewallRule{
		entity0,
	}

	modelIn := NewMockFirewallRulesInput(ctrl)
	modelIn.EXPECT().FirewallRules().Return(entities)

	modelOut := NewMockFirewallRulesOutput(ctrl)
	modelOut.EXPECT().UpdateModelConfig(map[string]interface{}{
		config.SSHAllowKey: "192.168.0.1/24",
	}, nil).Return(errors.New("fail"))

	m := ImportFirewallRules{}
	err := m.Execute(modelIn, modelOut)
	c.Assert(err, gc.ErrorMatches, "fail")
}

func (s *MigrationImportTasksSuite) firewallRule(ctrl *gomock.Controller, id, service string, whitelist []string) *MockFirewallRule {
	entity := NewMockFirewallRule(ctrl)
	entity.EXPECT().WellKnownService().Return(service)
	entity.EXPECT().WhitelistCIDRs().Return(whitelist)
	return entity
}
