// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

//go:generate go run go.uber.org/mock/mockgen -typed -package usertimeupdater -self_package github.com/juju/juju/internal/worker/usertimeupdater -destination service_mock_test.go github.com/juju/juju/internal/worker/usertimeupdater AccessService
