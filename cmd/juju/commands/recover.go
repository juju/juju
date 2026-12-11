// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"context"

	"github.com/juju/juju/api/jujuclient"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/backups"
	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/cmd/modelcmd"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

// recoveryProvisioner allocates a replacement using validated archive metadata.
// The client store supplies credentials for the target cloud.
type recoveryProvisioner func(
	command *recoveryCommand,
	ctx *cmd.Context,
	store jujuclient.ClientStore,
	archivePath string,
	info *recovery.ArchiveInfo,
) error

func newRecoveryCommand() cmd.Command {
	return newRecoveryCommandWithProvisioner(provisionRecovery)
}

func newRecoveryCommandWithProvisioner(provision recoveryProvisioner) cmd.Command {
	c := &recoveryCommand{provision: provision, tryAPI: common.TryAPI}
	c.CanClearCurrentModel = true
	return modelcmd.Wrap(c, modelcmd.WrapSkipModelFlags, modelcmd.WrapSkipDefaultModel)
}

type recoveryCommand struct {
	modelcmd.ModelCommandBase
	archivePath   string
	assertionPath string
	provision     recoveryProvisioner
	tryAPI        func(context.Context, *modelcmd.ModelCommandBase) error
}

const usageRecoverDetails = `Use a backup archive and its matching unsigned SHA-256 assertion to recover
a controller on a replacement machine or in a replacement Kubernetes namespace.

The client must be able to resolve the cloud named in the archive and
authenticate to provision on that provider. If the cloud is not already
available locally, add it with ` + "`juju add-cloud --client`" + ` or ` + "`juju add-k8s --client`" + `.

For machine recovery, the client must match the archive's major and minor
version and, for a prerelease, its tag and prerelease number. The client
needs a local Juju SSH private key to connect to the replacement. Juju
installs the matching public key for machine access, not controller API
access.

For Kubernetes recovery, the client version must match the archive's agent
version exactly, including any build number. For a personal cloud, Juju
needs a local kubeconfig context with the same name as the cloud to detect
the host-cloud region or fall back to ` + "`other`" + `. Without that context,
the cloud definition must explicitly record a host-cloud region. See
` + "`juju help add-k8s`" + ` for initial discovery and ` + "`--region`" + `.
To set the region on an existing personal cloud, add ` + "`host-cloud-region`" + `
to its cloud definition file and supply the file with
` + "`juju update-k8s <cloud-name> --client -f <file>`" + `.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/#recovering-a-controller`

const usageRecoverExamples = `
Recover a controller using a backup archive and its matching assertion:

    juju recover production.tar.gz production.assert
`

func (c *recoveryCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "recover",
		Args:     "<backup-file> <assertion-file>",
		Purpose:  "Recover a controller from a backup archive.",
		Doc:      usageRecoverDetails,
		Examples: usageRecoverExamples,
		SeeAlso:  []string{"bootstrap", "create-backup", "unregister"},
	})
}

func (c *recoveryCommand) Init(args []string) error {
	switch {
	case len(args) == 0 || args[0] == "":
		return errors.New("a backup archive is required")
	case len(args) == 1 || args[1] == "":
		return errors.New("a backup assertion file is required")
	}
	if err := cmd.CheckEmpty(args[2:]); err != nil {
		return err
	}
	c.archivePath = args[0]
	c.assertionPath = args[1]
	return nil
}

func (c *recoveryCommand) Run(ctx *cmd.Context) error {
	archivePath := ctx.AbsPath(c.archivePath)
	assertionPath := ctx.AbsPath(c.assertionPath)
	assertion, err := c.readAssertion(assertionPath)
	if err != nil {
		return err
	}
	info, err := internalrecovery.ValidateArchive(ctx.Context, logger, archivePath, assertion.Checksum)
	if err != nil {
		return errors.Errorf("invalid recovery archive: %w", err)
	}
	if info.ControllerName != "" {
		if _, err := c.ClientStore().ControllerByName(info.ControllerName); err == nil {
			return errors.Errorf(
				"controller %q is already registered locally; run 'juju unregister %s' before recovering",
				info.ControllerName, info.ControllerName)
		} else if !errors.Is(err, coreerrors.NotFound) {
			return errors.Errorf("checking local controller %q: %w", info.ControllerName, err)
		}
	}
	return c.provision(c, ctx, c.ClientStore(), archivePath, info)
}

// readAssertion opens and parses the backup assertion file. Every open,
// read and close failure carries the assertion filename; a parse error
// wins over a close failure.
func (c *recoveryCommand) readAssertion(assertionPath string) (*backups.Assertion, error) {
	file, err := c.Filesystem().Open(assertionPath)
	if err != nil {
		return nil, errors.Errorf("reading backup assertion %q: %w", assertionPath, err)
	}
	assertion, err := backups.ReadAssertion(file)
	closeErr := file.Close()
	if err != nil {
		return nil, errors.Errorf("reading backup assertion %q: %w", assertionPath, err)
	}
	if closeErr != nil {
		return nil, errors.Errorf("reading backup assertion %q: %w", assertionPath, closeErr)
	}
	return assertion, nil
}
