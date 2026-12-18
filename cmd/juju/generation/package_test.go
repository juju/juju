// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

//go:generate go run github.com/canonical/gomock/mockgen -package generation -destination api_mock_test.go github.com/juju/juju/cmd/juju/generation AddGenerationAPI
