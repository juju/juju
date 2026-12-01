// Copyright 2023 Canonical Ltd.
// Licensed under the LGPLv3, see LICENCE file for details.

package bootstrap

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	stderrors "errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/juju/clock"
	"github.com/juju/retry"

	"github.com/juju/juju/api"
	"github.com/juju/juju/controller"
	corearch "github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	domainapplication "github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/deployment/charm/charmdownloader"
	"github.com/juju/juju/domain/deployment/charm/repository"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/internal/errors"
)

const (
	controllerCharmDownloadRetryAttempts = 3
	controllerCharmDownloadRetryDelay    = 20 * time.Second
)

// DeployCharmInfo holds the result of deploying a charm.
type DeployCharmInfo struct {
	URL             *charm.URL
	Charm           charm.Charm
	Origin          *corecharm.Origin
	DownloadInfo    *corecharm.DownloadInfo
	ArchivePath     string
	ObjectStoreUUID objectstore.UUID
}

// Validate validates the DeployCharmInfo.
func (d DeployCharmInfo) Validate() error {
	if d.URL == nil {
		return errors.Errorf("URL is nil").Add(coreerrors.NotValid)
	}
	if d.Charm == nil {
		return errors.Errorf("Charm is nil").Add(coreerrors.NotValid)
	}
	if d.Origin == nil {
		return errors.Errorf("Origin is nil").Add(coreerrors.NotValid)
	}
	if err := d.Origin.Validate(); err != nil {
		return errors.Errorf("Origin: %w", err)
	}
	return nil
}

// ControllerCharmDeployer is the interface that is used to deploy the
// controller charm.
type ControllerCharmDeployer interface {
	// DeployLocalCharm deploys the controller charm from the local charm
	// store.
	DeployLocalCharm(context.Context, string, corebase.Base) (DeployCharmInfo, error)

	// DeployCharmhubCharm deploys the controller charm from charm hub.
	DeployCharmhubCharm(context.Context, string, corebase.Base) (DeployCharmInfo, error)

	// EnsureControllerApplication creates the controller application if needed
	// and completes its setup, including exposure. It is safe to retry.
	EnsureControllerApplication(context.Context, DeployCharmInfo) error

	// ControllerCharmBase returns the base used for deploying the controller
	// charm.
	ControllerCharmBase() (corebase.Base, error)

	// ControllerCharmArch returns the architecture used for deploying the
	// controller charm.
	ControllerCharmArch() string
}

// HTTPClient is the interface that is used to make HTTP requests.
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

// CharmHubRepoFunc is the function that is used to create a charm repository.
type CharmHubRepoFunc func(repository.CharmHubRepositoryConfig) (corecharm.Repository, error)

// Downloader defines an API for downloading and storing charms.
type Downloader interface {
	// Download looks up the requested charm using the appropriate store, downloads
	// it to a temporary file and passes it to the configured storage API so it can
	// be persisted.
	//
	// The resulting charm is verified to be the right hash. It expected that the
	// origin will always have the correct hash following this call.
	//
	// Returns [ErrInvalidHash] if the hash of the downloaded charm does not match
	// the expected hash.
	Download(ctx context.Context, url *url.URL, hash string) (*charmdownloader.DownloadResult, error)
}

// CharmDownloaderFunc is the function that is used to create a charm
// downloader.
type CharmDownloaderFunc func(HTTPClient, logger.Logger) Downloader

// BaseDeployerConfig holds the configuration for a baseDeployer.
type BaseDeployerConfig struct {
	DataDir              string
	ApplicationService   ApplicationService
	AgentPasswordService AgentPasswordService
	ModelConfigService   ModelConfigService
	Constraints          constraints.Value
	BootstrapAddresses   network.ProviderAddresses
	ControllerConfig     controller.Config
	NewCharmHubRepo      CharmHubRepoFunc
	NewCharmDownloader   CharmDownloaderFunc
	CharmhubHTTPClient   HTTPClient
	// ControllerCharmPath is the raw --controller-charm-path value: a
	// local archive path, an explicit Charmhub reference, or empty for
	// the topology's default package. The deployer interprets it.
	ControllerCharmPath string
	Channel             charm.Channel
	Logger              logger.Logger
	Clock               clock.Clock
}

// Validate validates the configuration.
func (c BaseDeployerConfig) Validate() error {
	if c.DataDir == "" {
		return errors.Errorf("DataDir").Add(coreerrors.NotValid)
	}
	if c.AgentPasswordService == nil {
		return errors.Errorf("AgentPasswordService").Add(coreerrors.NotValid)
	}
	if c.ModelConfigService == nil {
		return errors.Errorf("ModelConfigService").Add(coreerrors.NotValid)
	}
	if c.BootstrapAddresses == nil {
		return errors.Errorf("BootstrapAddresses").Add(coreerrors.NotValid)
	}
	if c.ControllerConfig == nil {
		return errors.Errorf("ControllerConfig").Add(coreerrors.NotValid)
	}
	if c.NewCharmHubRepo == nil {
		return errors.Errorf("NewCharmHubRepo").Add(coreerrors.NotValid)
	}
	if c.NewCharmDownloader == nil {
		return errors.Errorf("NewCharmDownloader").Add(coreerrors.NotValid)
	}
	if c.CharmhubHTTPClient == nil {
		return errors.Errorf("CharmhubHTTPClient").Add(coreerrors.NotValid)
	}
	if c.Logger == nil {
		return errors.Errorf("Logger").Add(coreerrors.NotValid)
	}
	if c.Clock == nil {
		return errors.Errorf("Clock").Add(coreerrors.NotValid)
	}
	return nil
}

type baseDeployer struct {
	dataDir             string
	applicationService  ApplicationService
	passwordService     AgentPasswordService
	modelConfigService  ModelConfigService
	bootstrapAddresses  network.ProviderAddresses
	constraints         constraints.Value
	controllerConfig    controller.Config
	newCharmHubRepo     CharmHubRepoFunc
	charmhubHTTPClient  HTTPClient
	charmDownloader     CharmDownloaderFunc
	controllerCharmPath string
	defaultCharmPackage string
	channel             charm.Channel
	logger              logger.Logger
	clock               clock.Clock
}

// makeBaseDeployer builds the shared deployer state. defaultCharmPackage
// is the topology's default controller charm package, supplied by the
// IAAS and Kubernetes deployer constructors.
func makeBaseDeployer(config BaseDeployerConfig, defaultCharmPackage string) baseDeployer {
	return baseDeployer{
		dataDir:             config.DataDir,
		applicationService:  config.ApplicationService,
		passwordService:     config.AgentPasswordService,
		modelConfigService:  config.ModelConfigService,
		bootstrapAddresses:  config.BootstrapAddresses,
		constraints:         config.Constraints,
		controllerConfig:    config.ControllerConfig,
		newCharmHubRepo:     config.NewCharmHubRepo,
		charmhubHTTPClient:  config.CharmhubHTTPClient,
		charmDownloader:     config.NewCharmDownloader,
		controllerCharmPath: config.ControllerCharmPath,
		defaultCharmPackage: defaultCharmPackage,
		channel:             config.Channel,
		logger:              config.Logger,
		clock:               config.Clock,
	}
}

// controllerCharmPackage returns the Charmhub package name that the
// controller charm is resolved from: the explicit non-local reference
// when the bootstrap supplied one, otherwise the topology's default
// package.
func (b *baseDeployer) controllerCharmPackage() string {
	if path := b.controllerCharmPath; path != "" && !corecharm.IsLocalCharmPath(path) {
		return path
	}
	return b.defaultCharmPackage
}

// validateControllerCharmPath rejects an explicit non-local Charmhub
// reference that names the other topology's controller charm package,
// whose charm manages the other platform's runtime paths and cannot run
// here, so a misdirected bootstrap fails actionably rather than in the
// charm itself.
func validateControllerCharmPath(path string, isK8s bool) error {
	wrongPackage, correctPackage := bootstrap.ControllerCharmNameK8s, bootstrap.ControllerCharmName
	topology := "Kubernetes"
	if isK8s {
		wrongPackage, correctPackage = bootstrap.ControllerCharmName, bootstrap.ControllerCharmNameK8s
		topology = "machine"
	}

	if path == "" || corecharm.IsLocalCharmPath(path) {
		return nil
	}
	curl, err := charm.ParseURL(path)
	if err != nil {
		return errors.Errorf(
			"controller charm path %q is not a valid charm reference: %w", path, err,
		).Add(coreerrors.NotValid)
	}
	if curl.Name != wrongPackage {
		return nil
	}
	return errors.Errorf(
		"%q is the %s controller charm package; use %q or omit --controller-charm-path",
		curl.Name, topology, correctPackage,
	).Add(coreerrors.NotValid)
}

// ControllerCharmArch returns the architecture used for deploying the
// controller charm.
func (b *baseDeployer) ControllerCharmArch() string {
	arch := corearch.DefaultArchitecture
	if b.constraints.HasArch() {
		arch = *b.constraints.Arch
	}
	return arch
}

// DeployLocalCharm deploys the controller charm from the local charm
// store.
func (b *baseDeployer) DeployLocalCharm(ctx context.Context, arch string, base corebase.Base) (DeployCharmInfo, error) {
	path := filepath.Join(b.dataDir, "charms", bootstrap.ControllerCharmArchive)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		// When the bootstrap was given a local controller charm, a
		// missing staged archive is a fatal input error. It must not be
		// reported as the ordinary not-found condition that permits a
		// Charmhub fallback, otherwise bootstrap would silently deploy
		// a charm other than the one that was requested.
		if corecharm.IsLocalCharmPath(b.controllerCharmPath) {
			return DeployCharmInfo{}, errors.Errorf(
				"missing staged controller charm %q: a local controller charm was requested, so bootstrap will not fall back to Charmhub",
				path,
			)
		}
		return DeployCharmInfo{}, errors.Errorf("opening charm with path %q", path).Add(coreerrors.NotFound)
	} else if err != nil {
		return DeployCharmInfo{}, errors.Capture(err)
	}

	sha256, sha384, err := b.calculateLocalCharmHashes(path, info.Size())
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("calculating hashes for %q: %w", path, err)
	}

	result, err := b.applicationService.ResolveControllerCharmDownload(ctx, domainapplication.ResolveControllerCharmDownload{
		SHA256: sha256,
		SHA384: sha384,
		Path:   path,
		Size:   info.Size(),
	})
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("resolving controller charm download: %w", err)
	}

	b.logger.Debugf(ctx, "Successfully deployed local Juju controller charm")

	// The revision of the charm will always be zero during bootstrap, so
	// there is no need to have additional logic to determine the revision.
	// Also there is no architecture, because that prevents the URL from
	// being parsed.

	origin := corecharm.Origin{
		Source:   corecharm.Local,
		Type:     "charm",
		Hash:     sha256,
		Revision: new(0),
		Platform: corecharm.Platform{
			Architecture: arch,
			OS:           base.OS,
			Channel:      base.Channel.String(),
		},
	}

	return DeployCharmInfo{
		URL: &charm.URL{
			Schema: charm.Local.String(),
			// The charm reference name is the topology's Charmhub
			// package name, matching the Charmhub resolution in
			// DeployCharmhubCharm.
			Name:     b.controllerCharmPackage(),
			Revision: 0,
		},
		Charm:           result.Charm,
		Origin:          &origin,
		ArchivePath:     result.ArchivePath,
		ObjectStoreUUID: result.ObjectStoreUUID,
	}, nil
}

// DeployCharmhubCharm deploys the controller charm from charm hub.
func (b *baseDeployer) DeployCharmhubCharm(ctx context.Context, arch string, base corebase.Base) (DeployCharmInfo, error) {
	modelCfg, err := b.modelConfigService.ModelConfig(ctx)
	if err != nil {
		return DeployCharmInfo{}, errors.Capture(err)
	}
	charmhubURL, _ := modelCfg.CharmHubURL()

	charmRepo, err := b.newCharmHubRepo(repository.CharmHubRepositoryConfig{
		Logger:             b.logger,
		CharmhubURL:        charmhubURL,
		CharmhubHTTPClient: b.charmhubHTTPClient,
	})
	if err != nil {
		return DeployCharmInfo{}, errors.Capture(err)
	}

	// The controller charm package is selected by the bootstrap topology,
	// or by the explicit Charmhub reference supplied by the bootstrap.
	name := b.controllerCharmPackage()
	curl := charm.MustParseURL(name)
	origin := corecharm.Origin{
		Source:  corecharm.CharmHub,
		Type:    "charm",
		Channel: &b.channel,
		Platform: corecharm.Platform{
			Architecture: arch,
			OS:           base.OS,
			Channel:      base.Channel.Track,
		},
	}

	// Since we're running on the machine to which the controller charm will be
	// deployed, we know the exact platform to ask for, no need to review the
	// supported base.
	//
	// We prefer the latest LTS bases, if the current base is not one,
	// charmRepo.ResolveWithPreferredChannel, will return an origin with the
	// latest LTS based on data provided by charmhub in the revision-not-found
	// error response.
	//
	// The controller charm doesn't have any base specific code.
	resolved, err := charmRepo.ResolveWithPreferredChannel(ctx, curl.Name, origin)
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("resolving %q: %w", name, err)
	}

	downloadInfo := resolved.EssentialMetadata.DownloadInfo

	downloadURL, err := url.Parse(downloadInfo.DownloadURL)
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("parsing download URL %q: %w", downloadInfo.DownloadURL, err)
	}

	charmDownloader := b.charmDownloader(b.charmhubHTTPClient, b.logger)
	downloadResult, err := b.downloadControllerCharm(ctx, charmDownloader, downloadURL, resolved.Origin.Hash)
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("downloading %q: %w", downloadURL, err)
	}

	// We can pass the computed SHA384 because we've ensured that the download
	// SHA256 was correct.

	result, err := b.applicationService.ResolveControllerCharmDownload(ctx, domainapplication.ResolveControllerCharmDownload{
		SHA256: resolved.Origin.Hash,
		SHA384: downloadResult.SHA384,
		Path:   downloadResult.Path,
		Size:   downloadResult.Size,
	})
	if err != nil {
		return DeployCharmInfo{}, errors.Errorf("resolving controller charm download: %w", err)
	}

	if resolved.Origin.Revision == nil {
		return DeployCharmInfo{}, errors.Errorf("resolved charm %q has no revision", resolved.URL)
	}

	b.logger.Debugf(ctx, "Successfully deployed charmhub Juju controller charm")

	curl = curl.
		WithRevision(*resolved.Origin.Revision).
		WithArchitecture(resolved.Origin.Platform.Architecture)

	return DeployCharmInfo{
		URL:             curl,
		Charm:           result.Charm,
		Origin:          &resolved.Origin,
		DownloadInfo:    &downloadInfo,
		ArchivePath:     result.ArchivePath,
		ObjectStoreUUID: result.ObjectStoreUUID,
	}, nil
}

func (b *baseDeployer) downloadControllerCharm(
	ctx context.Context,
	charmDownloader Downloader,
	downloadURL *url.URL,
	hash string,
) (*charmdownloader.DownloadResult, error) {
	var downloadResult *charmdownloader.DownloadResult
	err := retry.Call(retry.CallArgs{
		Func: func() error {
			result, err := charmDownloader.Download(ctx, downloadURL, hash)
			if err != nil {
				return errors.Capture(err)
			}
			downloadResult = result
			return nil
		},
		IsFatalError: func(err error) bool {
			return !isTransientControllerCharmDownloadError(err)
		},
		Attempts: controllerCharmDownloadRetryAttempts,
		Delay:    controllerCharmDownloadRetryDelay,
		Clock:    b.clock,
		NotifyFunc: func(err error, attempt int) {
			b.logger.Warningf(
				ctx,
				"failed to download controller charm, attempt %d: %v",
				attempt,
				err,
			)
		},
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return downloadResult, nil
}

func isTransientControllerCharmDownloadError(err error) bool {
	if err == nil {
		return false
	}
	if stderrors.Is(err, context.Canceled) || stderrors.Is(err, context.DeadlineExceeded) {
		return false
	}

	// TODO (stickupkid): We can add more transient error types here as we
	// identify them, for example, errors related to temporary network issues.

	var netErr net.Error
	if stderrors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func (b *baseDeployer) calculateLocalCharmHashes(path string, expectedSize int64) (string, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", "", errors.Errorf("opening %q: %w", path, err)
	}

	hasher256 := sha256.New()
	hasher384 := sha512.New384()

	if size, err := io.Copy(io.MultiWriter(hasher256, hasher384), file); err != nil {
		return "", "", errors.Errorf("hashing %q: %w", path, err)
	} else if size != expectedSize {
		return "", "", errors.Errorf("expected %d bytes, got %d", expectedSize, size)
	}

	sha256 := hex.EncodeToString(hasher256.Sum(nil))
	sha384 := hex.EncodeToString(hasher384.Sum(nil))
	return sha256, sha384, nil
}

func (b *baseDeployer) createCharmSettings(ch charm.Charm) (charm.Config, error) {
	cfg := charm.Config{
		"is-juju": true,
	}
	cfg["identity-provider-url"] = b.controllerConfig.IdentityURL()

	// Attempt to set the controller URL on to the controller charm config.
	addr := b.controllerConfig.PublicDNSAddress()
	if addr == "" {
		if providerAddress, ok := b.bootstrapAddresses.OneMatchingScope(network.ScopeMatchPublic); ok {
			addr = providerAddress.MachineAddress.Host()
		}
	}
	if addr != "" {
		cfg["controller-url"] = api.ControllerAPIURL(addr, b.controllerConfig.APIPort())
	}

	// Pass the bootstrap ssh server port through to the charm, which owns it
	// from here on. Older charms don't have the option and an unknown option
	// fails the deploy, so only set it if the charm has it.
	if spec := ch.Config(); spec != nil {
		if _, ok := spec.Options["ssh-server-port"]; ok {
			cfg["ssh-server-port"] = int64(b.controllerConfig.SSHServerPort())
		}
	}
	return cfg, nil
}

// ensureControllerApplicationExposed seeds exposure during bootstrap. A retry
// must finish a failed exposure without overwriting existing exposure settings.
func (b *baseDeployer) ensureControllerApplicationExposed(ctx context.Context) error {
	exposed, err := b.applicationService.IsApplicationExposed(ctx, bootstrap.ControllerApplicationName)
	if err != nil {
		return errors.Errorf("checking controller application exposure: %w", err)
	}
	if exposed {
		return nil
	}

	// Let the application service supply the default wildcard endpoint and
	// IPv4/IPv6 CIDRs for ports opened by the controller charm.
	if err := b.applicationService.MergeExposeSettings(ctx, bootstrap.ControllerApplicationName, nil); err != nil {
		return errors.Errorf("exposing controller application: %w", err)
	}
	return nil
}

func (b *baseDeployer) controllerDownloadInfo(schema string, info *corecharm.DownloadInfo) (*applicationcharm.DownloadInfo, error) {
	// DownloadInfo is not required for local charms, so we only set it if
	// it's not nil.
	if schema == charm.Local.String() && info != nil {
		return nil, errors.New("download info should not be set for local charms")
	}

	if info == nil {
		return nil, nil
	}

	return &applicationcharm.DownloadInfo{
		Provenance:         applicationcharm.ProvenanceBootstrap,
		CharmhubIdentifier: info.CharmhubIdentifier,
		DownloadURL:        info.DownloadURL,
		DownloadSize:       info.DownloadSize,
	}, nil
}
