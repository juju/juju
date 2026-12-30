// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/juju/tc"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/language/pkg/go/transformer"
	"github.com/openfga/openfga/pkg/server"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/openfga/openfga/pkg/tuple"
	"github.com/openfga/openfga/pkg/typesystem"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/juju/juju/domain/access/authorization"
)

func (s *controllerSchemaSuite) TestOpenFGAModelV1PatchDoesNotChange(c *tc.C) {
	const digest = "eae9d854cdf62a51ec737ae12e7978c739c7477a162349f51d4ae7ad12b9261a"
	patch, err := controllerSchemaDir.ReadFile("dqlite/controller/sql/0350-openfga-model-v1.sql")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(fmt.Sprintf("%x", sha256.Sum256(patch)), tc.Equals, digest,
		tc.Commentf("add a new model version and patch instead of changing the frozen seed"))
}

func (s *controllerSchemaSuite) TestOpenFGABootstrapModel(c *tc.C) {
	s.applyDDL(c, ControllerDDL())

	var store, modelID string
	var data []byte
	err := s.DB().QueryRowContext(c.Context(), `
SELECT s.id, m.model_id, m.model
FROM openfga_store AS s
JOIN openfga_authorization_model AS m ON m.store_id = s.id
WHERE s.name = 'juju' AND s.deleted_at IS NULL
ORDER BY m.model_id DESC
LIMIT 1`).Scan(&store, &modelID, &data)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(store, tc.Equals, authorization.StoreID)
	c.Check(modelID, tc.Equals, authorization.ModelV1ID)
	compiledModel, err := transformer.TransformDSLToProto(authorization.ModelDSL)
	c.Assert(err, tc.ErrorIsNil)
	compiledModel.Id = authorization.ModelV1ID
	_, err = typesystem.NewAndValidate(c.Context(), compiledModel)
	c.Assert(err, tc.ErrorIsNil)
	var model openfgav1.AuthorizationModel
	c.Assert(protojson.Unmarshal(data, &model), tc.ErrorIsNil)
	c.Check(proto.Equal(&model, compiledModel), tc.IsTrue,
		tc.Commentf("the latest frozen model must match model.fga"))
	c.Assert(model.GetId(), tc.Equals, modelID)

	ds := memory.New()
	fga, err := server.NewServerWithOpts(server.WithDatastore(ds))
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(fga.Close)
	c.Assert(ds.WriteAuthorizationModel(c.Context(), store, &model), tc.ErrorIsNil)

	alice := "user:332db5ee-e88d-4783-b762-fcdabd90c1ab"
	bob := "user:ff49d7e2-837c-4e23-b7a0-c612acddaa31"
	carol := "user:f0f52f65-e9c6-488e-9042-bfcc19cf07a6"
	controller := "controller:cdc807b0-c099-409a-b06c-a4502992af2c"
	otherController := "controller:d893e376-06e4-499c-a7fd-f9365919da84"
	modelA := "model:1e4855b5-b8b3-4ef4-af6c-bc897023e1d9"
	modelB := "model:4c302ccd-495c-483b-8846-b914b1741326"
	otherModel := "model:106c3106-2b44-4e6e-ba70-78d04b136842"
	cloud := "cloud:e77229f0-09b3-46fa-aeb0-f3cba64f407c"
	otherCloud := "cloud:04e33b93-0d62-45f3-93e5-81aeec10f2c4"
	offer := "applicationoffer:f01263aa-ddd4-4f70-8dc9-2784c249206f"
	otherOffer := "applicationoffer:38bb86fe-89d0-42a5-b4ec-719bca01ee45"
	foreignOffer := "applicationoffer:1358c44b-f1c6-42dd-8d02-3fe95b091b36"
	missingOffer := "applicationoffer:4bc72fb7-7809-49c2-86c1-70a1a0c0e34d"
	formerOffer := "applicationoffer:3ccea04d-5890-4d00-bf4b-df1e353527dc"
	c.Assert(ds.Write(c.Context(), store, nil, []*openfgav1.TupleKey{
		tuple.NewTupleKey(controller, "administrator", alice),
		tuple.NewTupleKey(modelA, "controller", controller),
		tuple.NewTupleKey(modelB, "controller", controller),
		tuple.NewTupleKey(otherModel, "controller", otherController),
		tuple.NewTupleKey(cloud, "controller", controller),
		tuple.NewTupleKey(otherCloud, "controller", otherController),
		tuple.NewTupleKey(offer, "model", modelA),
		tuple.NewTupleKey(otherOffer, "model", modelB),
		tuple.NewTupleKey(foreignOffer, "model", otherModel),
		tuple.NewTupleKey(formerOffer, "model", modelA),
		tuple.NewTupleKey(modelA, "administrator", bob),
		tuple.NewTupleKey(modelA, "writer", carol),
		tuple.NewTupleKey(offer, "reader", "user:*"),
	}), tc.ErrorIsNil)

	for _, test := range []struct {
		user, object, relations string
		allowed                 bool
	}{
		{alice, controller, "login administrator", true},
		{alice, modelA, "reader writer administrator", true},
		{alice, cloud, "add_model administrator", true},
		{alice, offer, "reader consumer administrator", true},
		{alice, otherModel, "reader writer administrator", false},
		{alice, otherCloud, "add_model administrator", false},
		{alice, foreignOffer, "reader consumer administrator", false},
		{bob, offer, "reader consumer administrator", true},
		{bob, otherOffer, "reader consumer administrator", false},
		{bob, missingOffer, "reader consumer administrator", false},
		// The graph still describes the former UUID until its tuples are removed.
		{bob, formerOffer, "administrator", true},
		{carol, modelA, "reader writer", true},
		{carol, modelA, "administrator", false},
		{"user:local-reader", offer, "reader", true},
		{"user:local-reader", offer, "consumer administrator", false},
		{"user:reader@external", offer, "reader", true},
		{"user:reader@external", offer, "consumer administrator", false},
		{"user:reader@external", otherOffer, "reader", false},
	} {
		for relation := range strings.FieldsSeq(test.relations) {
			result, err := fga.Check(c.Context(), &openfgav1.CheckRequest{
				StoreId:              store,
				AuthorizationModelId: modelID,
				TupleKey:             tuple.NewCheckRequestTupleKey(test.object, relation, test.user),
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(result.GetAllowed(), tc.Equals, test.allowed, tc.Commentf("%s %s %s", test.user, relation, test.object))
		}
	}
}
