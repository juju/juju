// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

//go:generate go run github.com/canonical/gomock/mockgen -package service -destination state_mock_test.go github.com/juju/juju/domain/secretbackend/service State
//go:generate go run github.com/canonical/gomock/mockgen -package service -destination watcherfactory_mock_test.go github.com/juju/juju/domain/secretbackend/service WatcherFactory
//go:generate go run github.com/canonical/gomock/mockgen -package service -destination provider_mock_test.go github.com/juju/juju/internal/secrets/provider SecretBackendProvider,SecretsBackend
//go:generate go run github.com/canonical/gomock/mockgen -package service -destination watcher_mock_test.go github.com/juju/juju/core/watcher StringsWatcher,NotifyWatcher
//go:generate go run github.com/canonical/gomock/mockgen -package service -destination token_mock_test.go github.com/juju/juju/core/leadership Token
//go:generate go run github.com/canonical/gomock/mockgen -package service -destination issuedtoken_mock_test.go github.com/juju/juju/domain/secretbackend/service SecretBackendIssuedTokenRecorder
