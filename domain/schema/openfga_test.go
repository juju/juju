// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/juju/tc"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/server"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/openfga/openfga/pkg/tuple"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/juju/juju/domain/access/authorisation"
)

func (s *controllerSchemaSuite) TestOpenFGAModelV1PatchDoesNotChange(c *tc.C) {
	const digest = "d27f3356d8bea081b9109d76fbf6dec7aadd937896afa90f1b1fc2608a8921f6"
	patch, err := controllerSchemaDir.ReadFile("controller/sql/0033-openfga-model-v1.sql")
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
WHERE s.name = 'juju' AND s.deleted_at IS NULL`).Scan(&store, &modelID, &data)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(store, tc.Equals, authorisation.StoreID)
	c.Check(modelID, tc.Equals, authorisation.ModelV1ID)
	modelJSON, err := authorisation.ModelV1JSON()
	c.Assert(err, tc.ErrorIsNil)
	var model, compiledModel openfgav1.AuthorizationModel
	c.Assert(protojson.Unmarshal(data, &model), tc.ErrorIsNil)
	c.Assert(protojson.Unmarshal([]byte(modelJSON), &compiledModel), tc.ErrorIsNil)
	c.Check(proto.Equal(&model, &compiledModel), tc.IsTrue,
		tc.Commentf("the frozen model must match the v1 DSL"))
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
	offer := "offer:f01263aa-ddd4-4f70-8dc9-2784c249206f"
	otherOffer := "offer:38bb86fe-89d0-42a5-b4ec-719bca01ee45"
	foreignOffer := "offer:1358c44b-f1c6-42dd-8d02-3fe95b091b36"
	missingOffer := "offer:4bc72fb7-7809-49c2-86c1-70a1a0c0e34d"
	formerOffer := "offer:3ccea04d-5890-4d00-bf4b-df1e353527dc"
	c.Assert(ds.Write(c.Context(), store, nil, []*openfgav1.TupleKey{
		tuple.NewTupleKey(controller, "superuser", alice),
		tuple.NewTupleKey(modelA, "parent_controller", controller),
		tuple.NewTupleKey(modelB, "parent_controller", controller),
		tuple.NewTupleKey(otherModel, "parent_controller", otherController),
		tuple.NewTupleKey(cloud, "parent_controller", controller),
		tuple.NewTupleKey(otherCloud, "parent_controller", otherController),
		tuple.NewTupleKey(offer, "parent_model", modelA),
		tuple.NewTupleKey(otherOffer, "parent_model", modelB),
		tuple.NewTupleKey(foreignOffer, "parent_model", otherModel),
		tuple.NewTupleKey(formerOffer, "parent_model", modelA),
		tuple.NewTupleKey(modelA, "admin", bob),
		tuple.NewTupleKey(modelA, "write", carol),
		tuple.NewTupleKey(offer, "read", "user:*"),
	}), tc.ErrorIsNil)

	for _, test := range []struct {
		user, object, relations string
		allowed                 bool
	}{
		{alice, controller, "can_login can_superuser", true},
		{alice, modelA, "can_read can_write can_admin", true},
		{alice, cloud, "can_add_model can_admin", true},
		{alice, offer, "can_read can_consume can_admin", true},
		{alice, otherModel, "can_read can_write can_admin", false},
		{alice, otherCloud, "can_add_model can_admin", false},
		{alice, foreignOffer, "can_read can_consume can_admin", false},
		{bob, offer, "can_read can_consume can_admin", true},
		{bob, otherOffer, "can_read can_consume can_admin", false},
		{bob, missingOffer, "can_read can_consume can_admin", false},
		// The graph still describes the former UUID until its tuples are removed.
		{bob, formerOffer, "can_admin", true},
		{carol, modelA, "can_read can_write", true},
		{carol, modelA, "can_admin", false},
		{"user:local-reader", offer, "can_read", true},
		{"user:local-reader", offer, "can_consume can_admin", false},
		{"user:reader@external", offer, "can_read", true},
		{"user:reader@external", offer, "can_consume can_admin", false},
		{"user:reader@external", otherOffer, "can_read", false},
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
