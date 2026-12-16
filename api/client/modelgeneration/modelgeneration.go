// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration

import (
	"context"

	"github.com/juju/juju/api/base"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/rpc/params"
)

// Option is a function that can be used to configure a Client.
type Option = base.Option

// WithTracer returns an Option that configures the Client to use the supplied
// tracer.
var WithTracer = base.WithTracer

// Client allows access to the ModelGeneration API facade.
type Client struct {
	base.ClientFacade
	facade base.FacadeCaller
}

// NewClient creates a new client for accessing the ModelGeneration facade.
func NewClient(st base.APICallCloser, options ...Option) *Client {
	frontend, backend := base.NewClientFacade(st, "ModelGeneration", options...)
	return &Client{
		ClientFacade: frontend,
		facade:       backend,
	}
}

// AddGeneration adds a new in-flight generation with the given name to the
// current model.
func (c *Client) AddGeneration(
	ctx context.Context, name string,
) (params.AddGenerationResult, error) {
	if c.BestAPIVersion() < 5 {
		return params.AddGenerationResult{}, errors.New(
			"model generations are not supported on this juju version",
		).Add(coreerrors.NotSupported)
	}

	var result params.AddGenerationResult
	if err := c.facade.FacadeCall(
		ctx, "AddGeneration", params.AddGenerationArg{Name: name}, &result,
	); err != nil {
		return params.AddGenerationResult{}, errors.Capture(err)
	}

	return result, nil
}
