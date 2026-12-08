// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package authorisation

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/openfga/language/pkg/go/transformer"
	"github.com/openfga/openfga/pkg/typesystem"
	"google.golang.org/protobuf/encoding/protojson"
)

// StoreID is the ID of Juju's bootstrapped OpenFGA store.
const StoreID = "01J00000000000000000000000"

// ModelV1ID is the ID of the first Juju authorisation model.
const ModelV1ID = "01J00000000000000000000001"

//go:embed model_v1.fga
var modelV1DSL string

var loadModelV1JSON = sync.OnceValues(encodeModelV1)

// ModelV1JSON returns Juju's first authorisation model as protobuf JSON.
func ModelV1JSON() (string, error) {
	return loadModelV1JSON()
}

func encodeModelV1() (string, error) {
	model, err := transformer.TransformDSLToProto(modelV1DSL)
	if err != nil {
		return "", fmt.Errorf("parsing authorisation model: %w", err)
	}
	model.Id = ModelV1ID
	if _, err := typesystem.NewAndValidate(context.Background(), model); err != nil {
		return "", fmt.Errorf("validating authorisation model: %w", err)
	}
	data, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(model)
	if err != nil {
		return "", err
	}
	// Normalise protobuf JSON, which does not guarantee stable formatting.
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	data, err = json.Marshal(value)
	return string(data), err
}
