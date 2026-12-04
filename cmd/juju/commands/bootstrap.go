// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"bufio"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	jujuclock "github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"
	"github.com/juju/schema"
	"github.com/juju/utils/v4/keyvalues"
	jujusshtools "github.com/juju/utils/v4/ssh"

	"github.com/juju/juju/caas"
	k8s "github.com/juju/juju/caas/kubernetes"
	jujucloud "github.com/juju/juju/cloud"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/constants"
	"github.com/juju/juju/cmd/juju/application/refresher"
	"github.com/juju/juju/cmd/juju/common"
	cmdcontroller "github.com/juju/juju/cmd/juju/controller"
	cmdmodel "github.com/juju/juju/cmd/juju/model"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/controller"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/semversion"
	corestorage "github.com/juju/juju/core/storage"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/bootstrap"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	environscmd "github.com/juju/juju/environs/cmd"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/sync"
	"github.com/juju/juju/internal/docker"
	"github.com/juju/juju/internal/featureflag"
	"github.com/juju/juju/internal/naturalsort"
	_ "github.com/juju/juju/internal/provider/all" // Import all the providers for bootstrap.
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	"github.com/juju/juju/internal/provider/lxd/lxdnames"
	"github.com/juju/juju/internal/proxy"
	"github.com/juju/juju/internal/ssh"
	"github.com/juju/juju/internal/storage"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/juju"
	"github.com/juju/juju/juju/osenv"
)

// provisionalProviders is the names of providers that are hidden behind
// feature flags.
var provisionalProviders = map[string]string{}

var usageBootstrapSummary = `
Initializes a cloud environment.`[1:]

var usageBootstrapDetailsPartOne = `
Used without arguments, bootstrap will step you through the process of
initializing a Juju cloud environment. Initialization consists of creating
a 'controller' model and provisioning a machine to act as controller.

Controller names may only contain lowercase letters, digits and hyphens, and
may not start with a hyphen.
We recommend you call your controller ‘username-region’ e.g. ‘fred-us-east-1’.
See ` + "`--clouds`" + ` for a list of clouds and credentials.
See ` + "`--regions <cloud>`" + ` for a list of available regions for a given cloud.

Credentials are set beforehand and are distinct from any other
configuration (see `[1:] + "`juju add-credential`" + `).

The 'controller' model typically does not run workloads. It should remain
pristine to run and manage Juju's own infrastructure for the corresponding
cloud. Additional models should be created with ` + "`juju add-model`" + ` for workload purposes.

If ` + "`--bootstrap-constraints`" + ` is used, its values will also apply to any
future controllers provisioned for high availability (HA).

If ` + "`--constraints`" + ` is used, its values will be set as the default
constraints for all future workload machines in the model, exactly as if
the constraints were set with ` + "`juju set-model-constraints`" + `.

It is possible to override constraints and the automatic machine selection
algorithm by assigning a "placement directive" via the '--to' option. This
dictates what machine to use for the controller. This would typically be
used with the MAAS provider (` + "`--to <host>.maas`" + `).

You can change the default timeout and retry delays used during the
bootstrap by changing the following settings in your configuration
(all values represent number of seconds):

    # How long to wait for a connection to the controller
    bootstrap-timeout: 1200  # default: 20 minutes
    # How long to wait between connection attempts to a controller address.
    bootstrap-retry-delay: 5  # default: 5 seconds
    # How often to refresh controller addresses from the API server.
    bootstrap-addresses-delay: 10  # default: 10 seconds

It is possible to override the base e.g. ` + "`ubuntu@22.04`" + `, Juju attempts
to bootstrap on to, by supplying a base argument to ` + "`--bootstrap-base`" + `.

An error is emitted if the determined base is not supported. Using the
` + "`--force`" + ` option to override this check:

    juju bootstrap --bootstrap-base=ubuntu@22.04 --force

Private clouds may need to specify their own custom image metadata and
tools/agent. Use ` + "`--metadata-source`" + ` whose value is a local directory.

By default, the Juju version of the agent binary that is downloaded and
installed on all models for the new controller will be the same as that
of the Juju client used to perform the bootstrap.
However, a user can specify a different agent version via the ` + "`--agent-version`" + `
option to bootstrap command. Juju will use this version for models' agents
as long as the client's version is from the same Juju release base.
In other words, a 4.1.1 client can bootstrap any 4.1.x agents but cannot
bootstrap any 4.0.x or 4.2.x agents.
The agent version can be specified a simple numeric version, e.g. 4.1.1.

For example, at the time when 3.6.0, 3.6.1 and 3.6.2 are released and your
agent stream is 'released' (default), then a 3.6.1 client can bootstrap:
   * a 3.6.0 controller by running ` + "`... bootstrap --agent-version=3.6.0 ...`" + `;
   * a 3.6.1 controller by running ` + "`... bootstrap ...`" + `;
   * a 3.6.2 controller by running ` + "`bootstrap --auto-upgrade`" + `.
However, if this client has a copy of the codebase, then a local copy of Juju
will be built and bootstrapped -- 3.6.1.1.

Bootstrapping to a Kubernetes cluster requires that the service set up to handle
requests to the controller be accessible outside the cluster. Typically this
means a service type of LoadBalancer is needed, and Juju does create such a
service if it knows it is supported by the cluster. This is performed by
interrogating the cluster for a well known managed deployment such as microk8s,
GKE or EKS.

When bootstrapping to a Kubernetes cluster Juju does not recognise, there's no
guarantee a load balancer is available, so Juju defaults to a controller
service type of ClusterIP. This may not be suitable, so there are three bootstrap
options available to tell Juju how to set up the controller service. Part of
the solution may require a load balancer for the cluster to be set up manually
first, or perhaps an external k8s service via a FQDN will be used
(this is a cluster specific implementation decision which Juju needs to be
informed about so it can set things up correctly). The three relevant bootstrap
options are (see list of bootstrap config items below for a full explanation):

- ` + "`controller-service-type`" + `
- ` + "`controller-external-name`" + `
- ` + "`controller-external-ips`" + `

Juju advertises those addresses to other controllers, so they must be resolveable from
other controllers for cross-model (cross-controller, actually) relations to work.

If a storage pool is specified using ` + "`--storage-pool`" + `, this will be created
in the controller model.

Authorized keys can be set by using --config authorized-keys and or
--config authorized-keys-path.
`

var usageBootstrapConfigTxt = `

Available keys for use with ` + "`--config`" + ` are:
`

var usageBootstrapDetailsPartTwo = `
`

const usageBootstrapExamples = `
    juju bootstrap
    juju bootstrap --clouds
    juju bootstrap --regions aws
    juju bootstrap aws
    juju bootstrap aws/us-east-1
    juju bootstrap google joe-us-east1
    juju bootstrap --config=~/config-rs.yaml google joe-syd
    juju bootstrap --agent-version=2.2.4 aws joe-us-east-1
    juju bootstrap --config bootstrap-timeout=1200 azure joe-eastus
    juju bootstrap aws --storage-pool name=secret --storage-pool type=ebs --storage-pool encrypted=true
	juju bootstrap lxd --bootstrap-base=ubuntu@22.04

For a bootstrap on Kubernetes, setting the service type of the Juju controller service to LoadBalancer:

    juju bootstrap --config controller-service-type=loadbalancer

For a bootstrap on Kubernetes, setting the service type of the Juju controller service to External:

    juju bootstrap --config controller-service-type=external --config controller-external-name=controller.juju.is
`

func newBootstrapCommand() cmd.Command {
	command := &bootstrapCommand{}
	command.clock = jujuclock.WallClock
	command.CanClearCurrentModel = true
	return modelcmd.Wrap(
		command,
		modelcmd.WrapSkipModelFlags,
		modelcmd.WrapSkipDefaultModel,
	)
}

// bootstrapCommand is responsible for launching the first machine in a juju
// environment, and setting up everything necessary to continue working.
type bootstrapCommand struct {
	modelcmd.ModelCommandBase

	clock jujuclock.Clock

	Constraints             constraints.Value
	ConstraintsStr          common.ConstraintsFlag
	BootstrapConstraints    constraints.Value
	BootstrapConstraintsStr common.BootstrapConstraintsFlag
	BootstrapBase           string
	BootstrapImage          string
	BuildAgent              bool
	BuildSnap               bool
	MetadataSource          string
	Placement               string
	KeepBrokenEnvironment   bool
	AutoUpgrade             bool
	AgentVersionParam       string
	AgentVersion            *semversion.Number
	config                  common.ConfigFlag
	modelDefaults           common.ConfigFlag
	storagePool             common.ConfigFlag

	showClouds          bool
	showRegionsForCloud string
	controllerName      string
	CredentialName      string
	Cloud               string
	Region              string
	noSwitch            bool
	interactive         bool

	ControllerCharmPath       string
	ControllerCharmChannelStr string
	ControllerCharmChannel    charm.Channel

	ControllerSnapPath       string
	ControllerSnapAssertPath string
	ControllerSnapChannelStr string
	ControllerSnapChannel    charm.Channel
	ControllerSnapRevision   string
	ControllerSnapStoreURL   string
	ControllerSnapStoreMode  bool

	// Force is used to allow a bootstrap to be run on unsupported series.
	Force bool
}

func (c *bootstrapCommand) Info() *cmd.Info {
	info := &cmd.Info{
		Name:     "bootstrap",
		Args:     "[<cloud name>[/region] [<controller name>]]",
		Examples: usageBootstrapExamples,
		SeeAlso: []string{
			"add-credential",
			"autoload-credentials",
			"add-model",
			"controller-config",
			"model-config",
			"set-constraints",
			"show-cloud",
		},
		Purpose: usageBootstrapSummary,
	}
	configKeys := c.configDetails()

	info.Doc = fmt.Sprintf("%s%s\n%s%s",
		usageBootstrapDetailsPartOne,
		usageBootstrapConfigTxt,
		configKeys.Format(),
		usageBootstrapDetailsPartTwo)
	return jujucmd.Info(info)
}

// ConfigCategoryKeys represents the collection of keys supported by the
// --config option during bootstrap grouped by the domain category the keys
// apply to within Juju.
type ConfigCategoryKeys struct {
	// BootstrapKeys describes the set of keys supported by --config as
	// bootstrap only config keys.
	BootstrapKeys map[string]common.PrintConfigSchema

	// ControllerKeys describes the set of keys supported by --config as
	// configuration items that will be applied to the controller during
	// bootstrap.
	ControllerKeys map[string]common.PrintConfigSchema

	// ModelKeys describes the set of keys supported by --config as
	// configuration items that will be applied to the controllers model during
	// bootstrap.
	ModelKeys map[string]common.PrintConfigSchema
}

// Format is responsible for returning a formatted categorised string of all
// the --config keys supported by bootstrap. This is used directly when
// generating help docs.
func (c ConfigCategoryKeys) Format() string {
	builder := strings.Builder{}

	if c.BootstrapKeys != nil {
		fmt.Fprint(&builder, "Bootstrap configuration keys:\n\n")
		output, _ := common.FormatConfigSchema(c.BootstrapKeys)
		fmt.Fprintln(&builder, output)
	}

	if c.ControllerKeys != nil {
		fmt.Fprint(&builder, "Controller configuration keys:\n\n")
		output, _ := common.FormatConfigSchema(c.ControllerKeys)
		fmt.Fprint(&builder, output)
	}

	if c.ModelKeys != nil {
		fmt.Fprint(&builder, "Model configuration keys (affecting the controller model):\n\n")
		output, _ := common.FormatConfigSchema(c.ModelKeys)
		fmt.Fprint(&builder, output)
	}

	return builder.String()
}

func (c *bootstrapCommand) configDetails() ConfigCategoryKeys {
	categoryKeys := ConfigCategoryKeys{}

	if modelCgf, err := cmdmodel.ConfigDetails(); err == nil {
		categoryKeys.ModelKeys = modelCgf
	}
	if controllerCgf, err := cmdcontroller.ConfigDetailsAll(); err == nil {
		categoryKeys.ControllerKeys = controllerCgf
	}

	categoryKeys.BootstrapKeys = make(map[string]common.PrintConfigSchema, len(bootstrap.BootstrapConfigSchema()))
	for key, attr := range bootstrap.BootstrapConfigSchema() {
		categoryKeys.BootstrapKeys[key] = common.PrintConfigSchema{
			Description: attr.Description,
			Type:        string(attr.Type),
		}
	}
	return categoryKeys
}

func (c *bootstrapCommand) setControllerName(controllerName string) {
	c.controllerName = strings.ToLower(controllerName)
}

func (c *bootstrapCommand) SetFlags(f *gnuflag.FlagSet) {
	c.ModelCommandBase.SetFlags(f)
	f.Var(&c.ConstraintsStr, "constraints", "Set model constraints")
	f.Var(&c.BootstrapConstraintsStr, "bootstrap-constraints", "Specify bootstrap machine constraints")
	f.StringVar(&c.BootstrapBase, "bootstrap-base", "", "Specify the base of the bootstrap machine")
	f.StringVar(&c.BootstrapImage, "bootstrap-image", "", "Specify the image of the bootstrap machine (requires `--bootstrap-constraints` specifying architecture)")
	f.BoolVar(&c.BuildAgent, "build-agent", false, "Build local version of agent binary before bootstrapping")
	f.BoolVar(&c.BuildSnap, "build-snap", false, "Build local controller snap before bootstrapping")
	f.StringVar(&c.MetadataSource, "metadata-source", "", "Local path to use as agent and/or image metadata source")
	f.StringVar(&c.Placement, "to", "", "Placement directive indicating an instance to bootstrap")
	f.BoolVar(&c.KeepBrokenEnvironment, "keep-broken", false,
		"Do not destroy the provisioned controller instance if bootstrap fails")
	f.BoolVar(&c.AutoUpgrade, "auto-upgrade", false, "After bootstrap, upgrade to the latest patch release")
	f.StringVar(&c.AgentVersionParam, "agent-version", "", "Version of agent binaries to use for Juju agents")
	f.StringVar(&c.CredentialName, "credential", "", "Credentials to use when bootstrapping")
	f.Var(&c.config, "config",
		"Specify a controller configuration file, or one or more configuration options. Model config keys only affect the controller model.\n    (`--config config.yaml [--config key=value ...])`")
	f.Var(&c.modelDefaults, "model-default",
		"Specify a configuration file, or one or more configuration\n    options to be set for all models, unless otherwise specified\n    (`--model-default config.yaml [--model-default key=value ...])`")
	f.Var(&c.storagePool, "storage-pool",
		"Specify options for an initial storage pool\n    'name' and 'type' are required, plus any additional attributes\n    (`--storage-pool pool-config.yaml [--storage-pool key=value ...]`)")
	f.BoolVar(&c.showClouds, "clouds", false,
		"Print the available clouds which can be used to bootstrap a Juju environment")
	f.StringVar(&c.showRegionsForCloud, "regions", "", "Print the available regions for the specified cloud")
	f.BoolVar(&c.noSwitch, "no-switch", false, "Do not switch to the newly created controller")
	f.BoolVar(&c.Force, "force", false, "Allow the bypassing of checks such as supported base")
	f.StringVar(&c.ControllerCharmPath, "controller-charm-path", "", "Path to a locally built controller charm")
	f.StringVar(&c.ControllerCharmChannelStr, "controller-charm-channel",
		fmt.Sprintf("%d.%d/stable", jujuversion.Current.Major, jujuversion.Current.Minor),
		"The Charmhub channel to download the controller charm from (if not using a local charm)")

	f.StringVar(&c.ControllerSnapPath, "controller-snap-path", "", "Path to a locally built controller snap")
	f.StringVar(&c.ControllerSnapAssertPath, "controller-snap-assert-path", "", "Path to a snap assertion file for the controller snap")
	f.StringVar(&c.ControllerSnapChannelStr, "controller-snap-channel",
		"",
		"The channel to install the controller snap from"+
			" (store installs; not used in local-snap mode; defaults to <major>.<minor>/edge)")
	f.StringVar(&c.ControllerSnapRevision, "controller-snap-revision", "", "Controller snap revision (store installs; not used in local-snap mode)")
	f.StringVar(&c.ControllerSnapStoreURL, "controller-snap-store-url", "",
		"URL of the snap store the client uses to resolve the controller snap channel/revision (overrides the default)")
}

func (c *bootstrapCommand) Init(args []string) (err error) {
	// Validate the bootstrap base looks like a base.
	if c.BootstrapBase != "" {
		if _, err := corebase.ParseBaseFromString(c.BootstrapBase); err != nil {
			return errors.NotValidf("base %q", c.BootstrapBase)
		}
	}

	if c.ControllerCharmPath != "" {
		if refresher.IsLocalURL(c.ControllerCharmPath) {
			_, err := c.Filesystem().Stat(c.ControllerCharmPath)
			if err != nil {
				return errors.Annotatef(err, "problem with --controller-charm-path")
			}
			ch, err := charm.ReadCharmArchive(c.ControllerCharmPath)
			if err != nil {
				return errors.Annotatef(err, "--controller-charm-path %q is not a valid charm", c.ControllerCharmPath)
			}
			// Both Charmhub controller charm packages (juju-controller for
			// machines, juju-controller-k8s for Kubernetes) pack archives
			// carrying the same charm metadata name as the controller
			// application.
			if ch.Meta().Name != bootstrap.ControllerApplicationName {
				return errors.Errorf("--controller-charm-path %q is not a %q charm", c.ControllerCharmPath,
					bootstrap.ControllerApplicationName)
			}
		}
	}

	c.ControllerCharmChannel, err = parseControllerCharmChannel(c.ControllerCharmChannelStr)
	if err != nil {
		return errors.NotValidf("controller charm channel %q", c.ControllerCharmChannelStr)
	}

	if c.ControllerSnapAssertPath != "" {
		// --controller-snap-assert-path requires --controller-snap-path. When only
		// --build-snap is set without an explicit path, this combination is
		// rejected because there is no snap path to associate the assertion with.
		// When both --build-snap and --controller-snap-path are set, the
		// combination is rejected in Run().
		if c.BuildSnap && c.ControllerSnapPath == "" {
			return errors.New("--controller-snap-assert-path requires --controller-snap-path; " +
				"it cannot be used with --build-snap")
		}

		_, err := c.Filesystem().Stat(c.ControllerSnapAssertPath)
		if err != nil {
			return errors.Annotatef(err, "--controller-snap-assert-path %q cannot be read", c.ControllerSnapAssertPath)
		}
	}

	if c.ControllerSnapChannelStr != "" {
		c.ControllerSnapChannel, err = parseControllerCharmChannel(c.ControllerSnapChannelStr)
		if err != nil {
			return errors.NotValidf("controller snap channel %q", c.ControllerSnapChannelStr)
		}
	}

	// Verify ControllerSnapRevision is an integer greater than 0
	if c.ControllerSnapRevision != "" {
		rev, err := strconv.Atoi(c.ControllerSnapRevision)
		if err != nil {
			return errors.NotValidf("controller snap revision %q is not a number", c.ControllerSnapRevision)
		}
		if rev <= 0 {
			return errors.NotValidf("controller snap revision %q is not a positive integer", c.ControllerSnapRevision)
		}
	}

	if c.showClouds && c.showRegionsForCloud != "" {
		return errors.New("--clouds and --regions can't be used together")
	}
	if c.showClouds {
		return cmd.CheckEmpty(args)
	}
	if c.showRegionsForCloud != "" {
		return cmd.CheckEmpty(args)
	}
	if c.AgentVersionParam != "" && c.BuildSnap {
		return errors.New("--agent-version and --build-snap can't be used together")
	}
	if c.AgentVersionParam != "" && c.BuildAgent {
		return errors.New("--agent-version and --build-agent can't be used together")
	}

	// Controller-snap source-mode contract: a store mode (channel or revision)
	// is mutually exclusive with a local snap path, and channel and revision
	// are mutually exclusive. Store modes no longer force --build-agent;
	// the snap version is the authoritative anchor for tool selection.
	isStoreMode := !c.ControllerSnapChannel.Empty() || c.ControllerSnapRevision != ""
	if isStoreMode {
		if c.ControllerSnapPath != "" {
			return errors.New("--controller-snap-path cannot be used with --controller-snap-channel" +
				" or --controller-snap-revision")
		}
		if c.BuildSnap {
			return errors.New("--build-snap cannot be used with --controller-snap-channel or --controller-snap-revision")
		}
		if c.ControllerSnapRevision != "" && !c.ControllerSnapChannel.Empty() {
			return errors.New("--controller-snap-channel and --controller-snap-revision cannot be used together")
		}
		if c.ControllerSnapAssertPath != "" {
			return errors.New("--controller-snap-assert-path cannot be used with --controller-snap-channel" +
				" or --controller-snap-revision")
		}
		if c.AgentVersionParam != "" || c.AutoUpgrade {
			return errors.New("--agent-version and --auto-upgrade cannot be used with a store-based controller snap;" +
				" the snap version is the authoritative bootstrap version")
		}
	}

	// Parse the placement directive. Bootstrap currently only
	// supports provider-specific placement directives.
	if c.Placement != "" {
		_, err = instance.ParsePlacement(c.Placement)
		if !errors.Is(err, instance.ErrPlacementScopeMissing) {
			// We only support unscoped placement directives for bootstrap.
			return errors.Errorf("unsupported bootstrap placement directive %q", c.Placement)
		}
	}
	if !c.AutoUpgrade {
		// With no auto upgrade chosen, we default to the version matching the bootstrap client.
		vers := jujuversion.Current
		c.AgentVersion = &vers
	}
	if c.AgentVersionParam != "" {
		if vers, err := semversion.ParseBinary(c.AgentVersionParam); err == nil {
			c.AgentVersion = &vers.Number
		} else if vers, err := semversion.Parse(c.AgentVersionParam); err == nil {
			c.AgentVersion = &vers
		} else {
			return err
		}
	}
	if c.AgentVersion != nil && (c.AgentVersion.Major != jujuversion.Current.Major || c.AgentVersion.Minor != jujuversion.Current.Minor) {
		return errors.Errorf("this client can only bootstrap %v.%v agents", jujuversion.Current.Major,
			jujuversion.Current.Minor)
	}

	switch len(args) {
	case 0:
		// no args or flags, go interactive.
		c.interactive = true
		return nil
	}
	c.Cloud = args[0]
	if i := strings.IndexRune(c.Cloud, '/'); i > 0 {
		c.Cloud, c.Region = c.Cloud[:i], c.Cloud[i+1:]
	}
	if ok := names.IsValidCloud(c.Cloud); !ok {
		return errors.NotValidf("cloud name %q", c.Cloud)
	}
	if len(args) > 1 {
		c.setControllerName(args[1])
		return cmd.CheckEmpty(args[2:])
	}
	return nil
}

func parseControllerCharmChannel(channelStr string) (charm.Channel, error) {
	ch, err := charm.ParseChannel(channelStr)
	if err != nil {
		return charm.Channel{}, err
	}

	if ch.Track == "" {
		ch.Track = fmt.Sprintf("%d.%d", jujuversion.Current.Major, jujuversion.Current.Minor)
	}
	if ch.Risk == "" {
		ch.Risk = charm.Stable
	}
	return ch, nil
}

// BootstrapInterface provides bootstrap functionality that Run calls to support cleaner testing.
type BootstrapInterface interface {
	// Bootstrap bootstraps a controller.
	Bootstrap(ctx environs.BootstrapContext, environ environs.BootstrapEnviron,
		args bootstrap.BootstrapParams) error

	// CloudDetector returns a CloudDetector for the given provider,
	// if the provider supports it.
	CloudDetector(environs.EnvironProvider) (environs.CloudDetector, bool)

	// CloudRegionDetector returns a CloudRegionDetector for the given provider,
	// if the provider supports it.
	CloudRegionDetector(environs.EnvironProvider) (environs.CloudRegionDetector, bool)

	// CloudFinalizer returns a CloudFinalizer for the given provider,
	// if the provider supports it.
	CloudFinalizer(environs.EnvironProvider) (environs.CloudFinalizer, bool)
}

type bootstrapFuncs struct{}

func (b bootstrapFuncs) Bootstrap(ctx environs.BootstrapContext, env environs.BootstrapEnviron,
	args bootstrap.BootstrapParams,
) error {
	return bootstrap.Bootstrap(ctx, env, args)
}

func (b bootstrapFuncs) CloudDetector(provider environs.EnvironProvider) (environs.CloudDetector, bool) {
	detector, ok := provider.(environs.CloudDetector)
	return detector, ok
}

func (b bootstrapFuncs) CloudRegionDetector(provider environs.EnvironProvider) (environs.CloudRegionDetector, bool) {
	detector, ok := provider.(environs.CloudRegionDetector)
	return detector, ok
}

func (b bootstrapFuncs) CloudFinalizer(provider environs.EnvironProvider) (environs.CloudFinalizer, bool) {
	finalizer, ok := provider.(environs.CloudFinalizer)
	return finalizer, ok
}

var getBootstrapFuncs = func() BootstrapInterface {
	return &bootstrapFuncs{}
}

var (
	bootstrapPrepareController = bootstrap.PrepareController
	environsDestroy            = environs.Destroy
	waitForAgentInitialisation = common.WaitForAgentInitialisation
)

var ambiguousDetectedCredentialError = errors.New(
	`
more than one credential detected
run juju autoload-credentials and specify a credential using the --credential argument`[1:],
)

var ambiguousCredentialError = errors.New(
	`
more than one credential is available
specify a credential using the --credential argument`[1:],
)

func (c *bootstrapCommand) parseConstraints(ctx *cmd.Context) (err error) {
	allAliases := map[string]string{}
	defer common.WarnConstraintAliases(ctx, allAliases)
	if c.ConstraintsStr.String() != "" {
		cons, aliases, err := constraints.ParseWithAliases(strings.Join(c.ConstraintsStr, " "))
		maps.Copy(allAliases, aliases)
		if err != nil {
			return err
		}
		c.Constraints = cons
	}
	if c.BootstrapConstraintsStr.String() != "" {
		cons, aliases, err := constraints.ParseWithAliases(strings.Join(c.BootstrapConstraintsStr, " "))
		maps.Copy(allAliases, aliases)
		if err != nil {
			return err
		}
		c.BootstrapConstraints = cons
	}
	return nil
}

// Run connects to the environment specified on the command line and bootstraps
// a juju in that environment if none already exists. If there is as yet no environments.yaml file,
// the user is informed how to create one.
func (c *bootstrapCommand) Run(ctx *cmd.Context) (resultErr error) {
	var isCAASController bool
	if err := c.parseConstraints(ctx); err != nil {
		return err
	}

	// Start by checking for usage errors, requests for information
	finished, err := c.handleCommandLineErrorsAndInfoRequests(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	if finished {
		return nil
	}

	// Run interactive bootstrap if needed/asked for
	if c.interactive {
		if err := c.runInteractive(ctx); err != nil {
			return errors.Trace(err)
		}
		// now run normal bootstrap using info gained above.
	}

	cloud, provider, err := c.cloud(ctx)
	if err != nil {
		return errors.Trace(err)
	}

	isCAASController = jujucloud.CloudIsCAAS(cloud)
	if isCAASController && c.BuildSnap {
		return errors.NotSupportedf("--build-snap when bootstrapping a k8s controller")
	}

	// If region is specified by the user, validate it here.
	// lp#1632735
	if c.Region != "" {
		_, err := jujucloud.RegionByName(cloud.Regions, c.Region)
		if err != nil {
			allRegions := make([]string, len(cloud.Regions))
			for i, one := range cloud.Regions {
				allRegions[i] = one.Name
			}
			if len(allRegions) > 0 {
				naturalsort.Sort(allRegions)
				plural := "s are"
				if len(allRegions) == 1 {
					plural = " is"
				}
				ctx.Infof("Available cloud region%v %v", plural, strings.Join(allRegions, ", "))
			}
			return errors.NotValidf("region %q for cloud %q", c.Region, c.Cloud)
		}
	}

	// Custom clouds may not have explicitly declared support for any auth-
	// types, in which case we'll assume that they support everything that
	// the provider supports.
	if len(cloud.AuthTypes) == 0 {
		for authType := range provider.CredentialSchemas() {
			cloud.AuthTypes = append(cloud.AuthTypes, authType)
		}
	}

	credentials, regionName, err := c.credentialsAndRegionName(ctx, provider, cloud)
	if err != nil {
		if errors.Is(err, errors.NotFound) {
			err = errors.NewNotFound(nil,
				fmt.Sprintf("%v\nSee `juju add-credential %s --help` for instructions", err, cloud.Name))
		}

		if err == cmd.ErrSilent {
			return err
		}
		return errors.Trace(err)
	}

	region, err := common.ChooseCloudRegion(cloud, regionName)
	if err != nil {
		return errors.Trace(err)
	}

	if c.controllerName == "" {
		c.setControllerName(defaultControllerName(cloud.Name, region.Name))
	}

	// set a Region so it's config can be found below.
	if c.Region == "" {
		c.Region = region.Name
	}

	bootstrapCfg, err := c.bootstrapConfigs(ctx, cloud, provider)
	if err != nil {
		return errors.Trace(err)
	}

	if isCAASController && (c.ControllerSnapPath != "" ||
		c.ControllerSnapAssertPath != "" ||
		!c.ControllerSnapChannel.Empty() ||
		c.ControllerSnapRevision != "" ||
		c.ControllerSnapStoreURL != "" ||
		c.BuildSnap) {
		return errors.NotSupportedf("controller-snap flags when bootstrapping a Kubernetes controller")
	}

	if err := validateControllerServiceArgs(isCAASController, bootstrapCfg.bootstrap); err != nil {
		return err
	}

	if !isCAASController {
		// --build-snap and --controller-snap-path are mutually exclusive
		// local source modes; the artifact source must be unambiguous.
		if c.BuildSnap && c.ControllerSnapPath != "" {
			return errors.New("--build-snap and --controller-snap-path cannot be used together")
		}

		// All snap source modes use the snap as the version anchor;
		// --agent-version would silently detach the agent tools from the
		// selected snap and is rejected for every mode that supplies a
		// controller snap.
		if (c.ControllerSnapPath != "" || c.BuildSnap) && c.AgentVersionParam != "" {
			return errors.New("--agent-version cannot be used with a controller snap;" +
				" the snap version is the authoritative bootstrap version")
		}

		// Determine the controller-snap source mode:
		//   - local path:   --controller-snap-path
		//   - local build:  --build-snap
		//   - channel:      --controller-snap-channel
		//   - pinned rev:   --controller-snap-revision
		//   - default:      no snap source flag -> store channel mode,
		//                    resolving the default latest/edge channel
		isStoreMode := !c.ControllerSnapChannel.Empty() || c.ControllerSnapRevision != ""
		isLocalBuild := c.BuildSnap
		if !isStoreMode && !isLocalBuild && c.ControllerSnapPath == "" {
			// No snap source flag was given: default to resolving the snap
			// from the store's default channel.
			isStoreMode = true
		}

		if isStoreMode {
			// The default-store case (no explicit snap flags) is
			// determined here; Init only rejects --agent-version and
			// --auto-upgrade for explicit channel/revision inputs.
			if c.AgentVersionParam != "" || c.AutoUpgrade {
				return errors.New("--agent-version and --auto-upgrade cannot be used with a store-based controller snap;" +
					" the snap version is the authoritative bootstrap version")
			}
			c.ControllerSnapStoreMode = true
		} else if isLocalBuild {
			ctx.Infof("Building controller snap from local source...")
			builtPath, err := bootstrap.BuildControllerSnap(ctx, ctx.Stdout, ctx.Stderr)
			if err != nil {
				return errors.Trace(err)
			}
			c.ControllerSnapPath = builtPath
		} else if c.ControllerSnapPath != "" {
			if _, err := c.Filesystem().Stat(c.ControllerSnapPath); err != nil {
				return errors.Annotatef(err, "--controller-snap-path %q cannot be read", c.ControllerSnapPath)
			}
		}
	}

	if bootstrapCfg.controller.ControllerName() != "" {
		return errors.NewNotValid(nil, "controller name cannot be set via config, please use cmd args")
	}

	// Read existing current controller so we can clean up on error.
	var oldCurrentController string
	store := c.ClientStore()
	oldCurrentController, err = modelcmd.DetermineCurrentController(store)
	if errors.Is(err, errors.NotFound) {
		oldCurrentController = ""
	} else if err != nil {
		return errors.Annotate(err, "error reading current controller")
	}

	defer func() {
		if resultErr == nil || errors.Is(resultErr, errors.AlreadyExists) {
			return
		}
		if oldCurrentController != "" {
			if err := store.SetCurrentController(oldCurrentController); err != nil {
				logger.Errorf(
					context.TODO(),
					"cannot reset current controller to %q: %v",
					oldCurrentController, err,
				)
			}
		}
		if err := store.RemoveController(c.controllerName); err != nil {
			logger.Errorf(
				context.TODO(),
				"cannot destroy newly created controller %q details: %v",
				c.controllerName, err,
			)
		}
	}()

	var bootstrapBase corebase.Base
	if c.BootstrapBase != "" {
		var err error
		bootstrapBase, err = corebase.ParseBaseFromString(c.BootstrapBase)
		if err != nil {
			return errors.NotValidf("bootstrap base %q", c.BootstrapBase)
		}
	}

	bootstrapCfg.controller[controller.ControllerName] = c.controllerName

	// Handle Ctrl-C during bootstrap by asking the bootstrap process to stop
	// early (and the above will then clean up resources).
	interrupted := make(chan os.Signal, 1)
	defer close(interrupted)

	ctx.InterruptNotify(interrupted)
	defer ctx.StopInterruptNotify(interrupted)

	var cancel context.CancelFunc
	stdCtx, cancel := context.WithTimeout(ctx, bootstrapCfg.bootstrap.BootstrapTimeout)

	defer func() {
		// If the context is an error state, then don't continue on processing
		// the bootstrap command.
		if stdCtx.Err() != nil {
			return
		}

		resultErr = handleChooseCloudRegionError(ctx, resultErr)
		if !c.showClouds && resultErr == nil {
			workloadType := ""
			if isCAASController {
				workloadType = "k8s "
			}

			ctx.Infof(`
Now you can run
	juju add-model <model-name>
to create a new model to deploy %sworkloads.
`, workloadType)
		}
	}()

	go func() {
		for range interrupted {
			select {
			case <-stdCtx.Done():
				// Ctrl-C already pressed
				return

			default:
				// Newline prefix is intentional, so output appears as
				// "^C\nCtrl-C pressed" instead of "^CCtrl-C pressed".
				_, _ = fmt.Fprintln(ctx.GetStderr(), "\nCtrl-C pressed, attempting to stop bootstrap and clean up resources")
				cancel()
			}
		}
	}()

	bootstrapCtx := environscmd.BootstrapContext(stdCtx, ctx)
	bootstrapPrepareParams := bootstrap.PrepareParams{
		ModelConfig:      bootstrapCfg.bootstrapModel,
		ControllerConfig: bootstrapCfg.controller,
		ControllerName:   c.controllerName,
		Cloud: environscloudspec.CloudSpec{
			Type:             cloud.Type,
			Name:             cloud.Name,
			Region:           region.Name,
			Endpoint:         region.Endpoint,
			IdentityEndpoint: region.IdentityEndpoint,
			StorageEndpoint:  region.StorageEndpoint,
			Credential:       credentials.credential,
			CACertificates:   cloud.CACertificates,
			SkipTLSVerify:    cloud.SkipTLSVerify,
		},
		CredentialName: credentials.name,
		AdminSecret:    bootstrapCfg.bootstrap.AdminSecret,
	}
	environ, err := bootstrapPrepareController(
		isCAASController, bootstrapCtx, store, bootstrapPrepareParams,
	)
	if err != nil {
		return errors.Trace(err)
	}

	// Validate the storage provider config.
	registry := environ
	for poolName, cfg := range bootstrapCfg.storagePools {
		poolAttrs := make(storage.Attrs)
		maps.Copy(poolAttrs, cfg)
		poolType, _ := poolAttrs[corestorage.BootstrapStoragePoolTypeKey].(string)
		delete(poolAttrs, corestorage.BootstrapStoragePoolNameKey)
		delete(poolAttrs, corestorage.BootstrapStoragePoolTypeKey)
		sc, err := storage.NewConfig(poolName, storage.ProviderType(poolType), poolAttrs)
		if err != nil {
			return errors.Trace(err)
		}
		p, err := registry.StorageProvider(sc.Provider())
		if err != nil {
			return errors.Annotatef(err, "invalid storage provider config")
		}
		err = p.ValidateConfig(sc)
		if err != nil {
			return errors.NewNotValid(err, "invalid storage provider config")
		}
	}

	supportedBootstrapBases := corebase.ControllerBases()
	logger.Tracef(context.TODO(), "supported bootstrap bases %v", supportedBootstrapBases)
	bootstrapSSHKeyFiles := jujusshtools.PrivateKeyFiles()
	if len(bootstrapSSHKeyFiles) == 0 {
		return errors.New("no Juju SSH keys available for bootstrap")
	}
	sort.Strings(bootstrapSSHKeyFiles)
	// Keep both slices in the same deterministic order so each private key is
	// paired with the corresponding public key during bootstrap.
	bootstrapSSHAuthorizedKeys, err := ssh.PublicKeysForPrivateKeyFiles(bootstrapSSHKeyFiles)
	if err != nil {
		return errors.Annotate(err, "reading Juju bootstrap SSH key")
	}

	bootstrapParams := bootstrap.BootstrapParams{
		ControllerName:                c.controllerName,
		BootstrapBase:                 bootstrapBase,
		SupportedBootstrapBases:       supportedBootstrapBases,
		BootstrapImage:                c.BootstrapImage,
		Placement:                     c.Placement,
		BuildAgent:                    c.BuildAgent,
		BuildAgentTarball:             sync.BuildAgentTarball,
		AgentVersion:                  c.AgentVersion,
		Cloud:                         cloud,
		CloudRegion:                   region.Name,
		ControllerConfig:              bootstrapCfg.controller,
		ControllerInheritedConfig:     bootstrapCfg.inheritedControllerAttrs,
		ControllerModelAuthorizedKeys: bootstrapCfg.bootstrap.AuthorizedKeys,
		BootstrapSSHAuthorizedKeys:    bootstrapSSHAuthorizedKeys,
		KeepBootstrapSSHKeys:          bootstrapCfg.bootstrap.KeepBootstrapSSHKeys,
		RegionInheritedConfig:         cloud.RegionConfig,
		AdminSecret:                   bootstrapCfg.bootstrap.AdminSecret,
		CAPrivateKey:                  bootstrapCfg.bootstrap.CAPrivateKey,
		SSHServerHostKey:              bootstrapCfg.bootstrap.SSHServerHostKey,
		ControllerServiceType:         bootstrapCfg.bootstrap.ControllerServiceType,
		ControllerExternalName:        bootstrapCfg.bootstrap.ControllerExternalName,
		ControllerExternalIPs:         append([]string(nil), bootstrapCfg.bootstrap.ControllerExternalIPs...),
		StoragePools:                  bootstrapCfg.storagePools,
		ControllerCharmPath:           c.ControllerCharmPath,
		ControllerCharmChannel:        c.ControllerCharmChannel,
		ControllerSnapPath:            c.ControllerSnapPath,
		ControllerSnapAssertPath:      c.ControllerSnapAssertPath,
		ControllerSnapChannel:         c.ControllerSnapChannel,
		ControllerSnapRevision:        c.ControllerSnapRevision,
		ControllerSnapStoreURL:        c.ControllerSnapStoreURL,
		ControllerSnapStoreMode:       c.ControllerSnapStoreMode,
		DialOpts: environs.BootstrapDialOpts{
			IdentityFiles:  bootstrapSSHKeyFiles,
			Timeout:        bootstrapCfg.bootstrap.BootstrapTimeout,
			RetryDelay:     bootstrapCfg.bootstrap.BootstrapRetryDelay,
			AddressesDelay: bootstrapCfg.bootstrap.BootstrapAddressesDelay,
		},
		Force: c.Force,
	}

	if err := store.SetCurrentModel(c.controllerName, ""); err != nil {
		return errors.Trace(err)
	}

	if !c.noSwitch {
		// set the current controller.
		if err := store.SetCurrentController(c.controllerName); err != nil {
			return errors.Trace(err)
		}
	}

	cloudRegion := c.Cloud
	if region.Name != "" {
		cloudRegion = fmt.Sprintf("%s/%s", cloudRegion, region.Name)
	}
	ctx.Infof(
		"Creating Juju controller %q on %s",
		c.controllerName, cloudRegion,
	)

	// handleBootstrapErrorFunc is a function that will be called to clean up
	// the environment if the bootstrap process fails.
	handleBootstrapErrorFunc := func() error {
		return environsDestroy(
			c.controllerName, environ, ctx, store,
		)
	}

	// If we error out for any reason, clean up the environment.
	defer func() {
		if resultErr == nil {
			return
		}

		if c.KeepBrokenEnvironment {
			ctx.Infof(`
bootstrap failed but --keep-broken was specified.
This means that cloud resources are left behind, but not registered to
your local client, as the controller was not successfully created.
However, you should be able to ssh into the machine using the user "ubuntu" and
their IP address for diagnosis and investigation.
When you are ready to clean up the failed controller, use your cloud console or
equivalent CLI tools to terminate the instances and remove remaining resources.

See %s.`[1:], "`juju kill-controller`")
			return
		}

		logger.Errorf(context.TODO(), "%v", resultErr)
		logger.Debugf(context.TODO(), "(error details: %v)", errors.Details(resultErr))
		// Set resultErr to cmd.ErrSilent to prevent
		// logging the error twice.
		resultErr = cmd.ErrSilent
		handleBootstrapError(ctx, handleBootstrapErrorFunc)
	}()

	if envMetadataSrc := os.Getenv(constants.EnvJujuMetadataSource); c.MetadataSource == "" && envMetadataSrc != "" {
		c.MetadataSource = envMetadataSrc
		ctx.Infof("Using metadata source directory %q", c.MetadataSource)
	}

	// If --metadata-source is specified, override the default tools metadata source so
	// SyncTools can use it, and also upload any image metadata.
	if c.MetadataSource != "" {
		bootstrapParams.MetadataDir = ctx.AbsPath(c.MetadataSource)
	}

	constraintsValidator, err := environ.ConstraintsValidator(ctx)
	if err != nil {
		return errors.Trace(err)
	}

	// Merge in any space constraints that should be implied from controller
	// space config.
	// Do it before calling merge, because the constraints will be validated
	// there.
	bootstrapConstraints := c.Constraints
	bootstrapConstraints.Spaces = bootstrapCfg.controller.AsSpaceConstraints(bootstrapConstraints.Spaces)

	// Merge environ and bootstrap-specific constraints.
	bootstrapParams.BootstrapConstraints, err = constraintsValidator.Merge(bootstrapConstraints, c.BootstrapConstraints)
	if err != nil {
		return errors.Trace(err)
	}
	logger.Infof(context.TODO(), "combined bootstrap constraints: %v", bootstrapParams.BootstrapConstraints)
	unsupported, err := constraintsValidator.Validate(bootstrapParams.BootstrapConstraints)
	if err != nil {
		return errors.Trace(err)
	}
	if len(unsupported) > 0 {
		logger.Warningf(context.TODO(),
			"unsupported constraints: %v", strings.Join(unsupported, ","))
	}

	bootstrapParams.ModelConstraints = c.Constraints

	if credentials.name == "" {
		// credentialName will be empty if the credential was detected.
		// We must supply a name for the credential in the database,
		// so choose one.
		credentials.name = credentials.detectedName
	}
	bootstrapParams.CloudCredential = credentials.credential
	bootstrapParams.CloudCredentialName = credentials.name

	// See if there's any additional agent environment options required.
	// eg JUJU_AGENT_TESTING_OPTIONS=foo=bar,timeout=2s
	// These are written to the agent.conf VALUES section.
	testingOptionsStr := os.Getenv("JUJU_AGENT_TESTING_OPTIONS")
	if len(testingOptionsStr) > 0 {
		opts, err := keyvalues.Parse(
			strings.Split(
				strings.ReplaceAll(testingOptionsStr, " ", ""), ",",
			), false,
		)
		if err != nil {
			return errors.Annotatef(err, "invalid JUJU_AGENT_TESTING_OPTIONS env value %q", testingOptionsStr)
		}
		for k, v := range opts {
			if bootstrapParams.ExtraAgentValuesForTesting == nil {
				bootstrapParams.ExtraAgentValuesForTesting = map[string]string{}
			}
			bootstrapParams.ExtraAgentValuesForTesting[k] = v
		}
	}

	if cloud.Type == jujucloud.CloudTypeKubernetes {
		if cloud.HostCloudRegion == k8s.K8sCloudOther {
			ctx.Infof("Bootstrap to generic Kubernetes cluster")
		} else {
			ctx.Infof("Bootstrap to Kubernetes cluster identified as %s",
				cloud.HostCloudRegion)
		}
	}

	bootstrapFuncs := getBootstrapFuncs()
	if err = bootstrapFuncs.Bootstrap(
		bootstrapCtx,
		environ,
		bootstrapParams,
	); err != nil {
		return errors.Annotate(err, "failed to bootstrap model")
	}

	if err = c.controllerDataRefresher(environ, ctx, bootstrapCfg); err != nil {
		return errors.Trace(err)
	}

	if err = c.SetModelIdentifier(modelcmd.JoinModelName(c.controllerName, bootstrap.ControllerModelName), false); err != nil {
		return errors.Trace(err)
	}

	// To avoid race conditions when running scripted bootstraps, wait
	// for the controller's machine agent to be ready to accept commands
	// before exiting this bootstrap command.
	tryAPIFunc := common.TryAPI
	if !isCAASController {
		tryAPIFunc = common.TryAPIAndCheckAgents
	}
	return waitForAgentInitialisation(
		bootstrapCtx,
		&c.ModelCommandBase,
		isCAASController,
		c.controllerName,
		tryAPIFunc,
	)
}

func (c *bootstrapCommand) controllerDataRefresher(
	environ environs.BootstrapEnviron,
	ctx context.Context,
	bootstrapCfg bootstrapConfigs,
) error {
	agentVersion := jujuversion.Current
	if c.AgentVersion != nil {
		agentVersion = *c.AgentVersion
	}

	// This logic allows polling for address info later during retries,
	// for example, when a load balancer needs time to be provisioned.
	var addrs []network.ProviderAddress
	var err error
	if env, ok := environ.(environs.InstanceBroker); ok {
		// IAAS.
		addrs, err = common.BootstrapEndpointAddresses(env, ctx)
		if err != nil {
			return errors.Trace(err)
		}
	} else if env, ok := environ.(caas.ServiceManager); ok {
		// CAAS.
		var svc *caas.Service
		svc, err = env.GetService(ctx, k8sconstants.JujuControllerStackName, false)
		if err != nil {
			return errors.Trace(err)
		}
		if len(svc.Addresses) == 0 {
			return errors.NotProvisionedf("k8s controller service %q address", svc.Id)
		}
		addrs = svc.Addresses
	} else {
		// This should never happen.
		return errors.New(
			"supplied BootstrapEnviron implements neither environs.InstanceBroker nor caas.ServiceGetterSetter",
		)
	}

	var proxier proxy.Proxier
	if conInfo, ok := environ.(environs.ConnectorInfo); ok {
		proxier, err = conInfo.ConnectionProxyInfo(ctx)
		if err != nil && !errors.Is(err, errors.NotFound) {
			return errors.Trace(err)
		}
	}

	// Use the retrieved bootstrap machine/service addresses to create
	// host/port endpoints for local storage.
	hps := make([]network.MachineHostPort, len(addrs))
	for i, addr := range addrs {
		hps[i] = network.MachineHostPort{
			MachineAddress: addr.MachineAddress,
			NetPort:        network.NetPort(bootstrapCfg.controller.APIPort()),
		}
	}
	return errors.Annotate(
		juju.UpdateControllerDetailsFromLogin(
			c.ClientStore(),
			c.controllerName,
			juju.UpdateControllerParams{
				AgentVersion:           agentVersion.String(),
				CurrentHostPorts:       []network.MachineHostPorts{hps},
				PublicDNSName:          newStringIfNonEmpty(bootstrapCfg.controller.AutocertDNSName()),
				MachineCount:           new(1),
				Proxier:                proxier,
				ControllerMachineCount: new(1),
			},
		),
		"saving bootstrap endpoint address",
	)
}

func (c *bootstrapCommand) handleCommandLineErrorsAndInfoRequests(ctx *cmd.Context) (bool, error) {
	if c.BootstrapImage != "" {
		if c.BootstrapBase == "" {
			return true, errors.Errorf("--bootstrap-image must be used with --bootstrap-base")
		}
		cons, err := constraints.Merge(c.Constraints, c.BootstrapConstraints)
		if err != nil {
			return true, errors.Trace(err)
		}
		if !cons.HasArch() {
			return true, errors.Errorf("--bootstrap-image must be used with --bootstrap-constraints, specifying architecture")
		}
	}
	if c.showClouds {
		return true, printClouds(ctx, c.ClientStore())
	}
	if c.showRegionsForCloud != "" {
		return true, printCloudRegions(ctx, c.showRegionsForCloud)
	}

	return false, nil
}

func (c *bootstrapCommand) cloud(ctx *cmd.Context) (jujucloud.Cloud, environs.EnvironProvider, error) {
	bootstrapFuncs := getBootstrapFuncs()
	fail := func(err error) (jujucloud.Cloud, environs.EnvironProvider, error) {
		return jujucloud.Cloud{}, nil, err
	}

	// Get the cloud definition identified by c.Cloud. If c.Cloud does not
	// identify a cloud in clouds.yaml, then we check if any of the
	// providers can detect a cloud with the given name. Otherwise, if the
	// cloud name identifies a provider *type* (e.g. "openstack"), then we
	// check if that provider can detect cloud regions, and synthesise a
	// cloud with those regions.
	var provider environs.EnvironProvider
	var cloud jujucloud.Cloud
	cloudptr, err := jujucloud.CloudByName(c.Cloud)
	if errors.Is(err, errors.NotFound) {
		cloud, provider, err = c.detectCloud(ctx, bootstrapFuncs)
		if err != nil {
			return fail(errors.Trace(err))
		}
	} else if err != nil {
		return fail(errors.Trace(err))
	} else {
		cloud = *cloudptr
		if err := checkProviderType(cloud.Type); err != nil {
			return fail(errors.Trace(err))
		}
		provider, err = environs.Provider(cloud.Type)
		if err != nil {
			return fail(errors.Trace(err))
		}
	}

	if finalizer, ok := bootstrapFuncs.CloudFinalizer(provider); ok {
		cloud, err = finalizer.FinalizeCloud(ctx, cloud)
		if err != nil {
			return fail(errors.Trace(err))
		}
	}

	if err = c.validateRegion(ctx, &cloud); err != nil {
		return fail(errors.Trace(err))
	}

	// Custom clouds may not have explicitly declared support for any auth-
	// types, in which case we'll assume that they support everything that
	// the provider supports.
	if len(cloud.AuthTypes) == 0 {
		for authType := range provider.CredentialSchemas() {
			cloud.AuthTypes = append(cloud.AuthTypes, authType)
		}
	}

	return cloud, provider, nil
}

func (c *bootstrapCommand) detectCloud(
	ctx *cmd.Context,
	bootstrapFuncs BootstrapInterface,
) (jujucloud.Cloud, environs.EnvironProvider, error) {
	fail := func(err error) (jujucloud.Cloud, environs.EnvironProvider, error) {
		return jujucloud.Cloud{}, nil, err
	}

	// Check if any of the registered providers can give us a cloud with
	// the specified name. The first one wins.
	for _, providerType := range environs.RegisteredProviders() {
		provider, err := environs.Provider(providerType)
		if err != nil {
			return fail(errors.Trace(err))
		}
		cloudDetector, ok := bootstrapFuncs.CloudDetector(provider)
		if !ok {
			continue
		}
		cloud, err := cloudDetector.DetectCloud(c.Cloud)
		if errors.Is(err, errors.NotFound) {
			continue
		} else if err != nil {
			return fail(errors.Trace(err))
		}
		return cloud, provider, nil
	}

	ctx.Verbosef("cloud %q not found, trying as a provider name", c.Cloud)
	provider, err := environs.Provider(c.Cloud)
	if errors.Is(err, errors.NotFound) {
		return fail(errors.NewNotFound(nil,
			fmt.Sprintf("unknown cloud %q, please try %q", c.Cloud, "juju update-public-clouds")))
	} else if err != nil {
		return fail(errors.Trace(err))
	}
	regionDetector, ok := bootstrapFuncs.CloudRegionDetector(provider)
	if !ok {
		ctx.Verbosef(
			"provider %q does not support detecting regions",
			c.Cloud,
		)
		return fail(errors.NewNotFound(nil,
			fmt.Sprintf("unknown cloud %q, please try %q", c.Cloud, "juju update-public-clouds")))
	}

	var cloudEndpoint string
	regions, err := regionDetector.DetectRegions()
	if errors.Is(err, errors.NotFound) {
		// It's not an error to have no regions. If the
		// provider does not support regions, then we
		// reinterpret the supplied region name as the
		// cloud's endpoint. This enables the user to
		// supply, for example, maas/<IP> or unmanaged/<IP>.
		if c.Region != "" {
			ctx.Verbosef("interpreting %q as the cloud endpoint", c.Region)
			cloudEndpoint = c.Region
			c.Region = ""
		}
	} else if err != nil {
		return fail(errors.Annotatef(
			err,
			"detecting regions for %q cloud provider",
			c.Cloud,
		))
	}
	schemas := provider.CredentialSchemas()
	authTypes := make([]jujucloud.AuthType, 0, len(schemas))
	for authType := range schemas {
		authTypes = append(authTypes, authType)
	}

	// Since we are iterating over a map, lets sort the authTypes so
	// they are always in a consistent order.
	sort.Sort(jujucloud.AuthTypes(authTypes))
	return jujucloud.Cloud{
		Name:      c.Cloud,
		Type:      c.Cloud,
		AuthTypes: authTypes,
		Endpoint:  cloudEndpoint,
		Regions:   regions,
	}, provider, nil
}

func (c *bootstrapCommand) validateRegion(ctx *cmd.Context, cloud *jujucloud.Cloud) error {
	if c.Region == "" {
		return nil
	}
	if _, err := jujucloud.RegionByName(cloud.Regions, c.Region); err == nil {
		return nil
	}
	allRegions := make([]string, len(cloud.Regions))
	for i, one := range cloud.Regions {
		allRegions[i] = one.Name
	}
	if len(allRegions) > 0 {
		naturalsort.Sort(allRegions)
		plural := "s are"
		if len(allRegions) == 1 {
			plural = " is"
		}
		ctx.Infof("Available cloud region%v %v", plural, strings.Join(allRegions, ", "))
	}
	return errors.NotValidf("region %q for cloud %q", c.Region, c.Cloud)
}

type bootstrapCredentials struct {
	credential   *jujucloud.Credential
	name         string
	detectedName string
}

// Get the credentials and region name.
func (c *bootstrapCommand) credentialsAndRegionName(
	ctx *cmd.Context,
	provider environs.EnvironProvider,
	cloud jujucloud.Cloud,
) (
	creds bootstrapCredentials,
	regionName string,
	err error,
) {
	store := c.ClientStore()

	// When looking for credentials, we should attempt to see if there are any
	// credentials that should be registered, before we get or detect them
	err = common.RegisterCredentials(ctx, store, provider, modelcmd.RegisterCredentialsParams{
		Cloud: cloud,
	})
	if err != nil {
		logger.Errorf(context.TODO(), "registering credentials errored %s", err)
	}

	var detected bool
	creds.credential, creds.name, regionName, detected, err = common.GetOrDetectCredential(
		ctx, store, provider, modelcmd.GetCredentialsParams{
			Cloud:          cloud,
			CloudRegion:    c.Region,
			CredentialName: c.CredentialName,
		},
	)
	switch errors.Cause(err) {
	case nil:
	case modelcmd.ErrMultipleCredentials:
		return bootstrapCredentials{}, "", ambiguousCredentialError
	case common.ErrMultipleDetectedCredentials:
		return bootstrapCredentials{}, "", ambiguousDetectedCredentialError
	default:
		return bootstrapCredentials{}, "", errors.Trace(err)
	}
	logger.Debugf(
		context.TODO(),
		"authenticating with region %q and credential %q (%v)",
		regionName, creds.name, creds.credential.Label,
	)
	if detected {
		creds.detectedName = creds.name
		creds.name = ""
	}
	return creds, regionName, nil
}

// bootstrapConfigs is a deconstructed representation of all of the config
// options supplied by a user at bootstrap time into their various buckets.
type bootstrapConfigs struct {
	bootstrapModel           map[string]any
	controller               controller.Config
	bootstrap                bootstrap.Config
	inheritedControllerAttrs map[string]any
	userConfigAttrs          map[string]any
	storagePools             map[string]storage.Attrs
}

func (c *bootstrapCommand) bootstrapConfigs(
	ctx *cmd.Context,
	cloud jujucloud.Cloud,
	provider environs.EnvironProvider,
) (
	bootstrapConfigs,
	error,
) {
	controllerModelUUID, err := uuid.NewUUID()
	if err != nil {
		return bootstrapConfigs{}, errors.Trace(err)
	}
	controllerUUID, err := uuid.NewUUID()
	if err != nil {
		return bootstrapConfigs{}, errors.Trace(err)
	}

	// Create a model config, and split out any controller
	// and bootstrap config attributes.
	combinedConfig := map[string]any{
		"type":         cloud.Type,
		"name":         bootstrap.ControllerModelName,
		config.UUIDKey: controllerModelUUID.String(),
	}

	userConfigAttrs, err := c.config.ReadAttrs(ctx)
	if err != nil {
		return bootstrapConfigs{}, errors.Trace(err)
	}

	modelDefaultConfigAttrs, err := c.modelDefaults.ReadAttrs(ctx)
	if err != nil {
		return bootstrapConfigs{}, errors.Trace(err)
	}

	// The provider may define some custom attributes specific
	// to the provider. These will be added to the model config.
	var providerAttrs map[string]any
	if ps, ok := provider.(config.ConfigSchemaSource); ok {
		providerAttrs = make(map[string]any)
		for attr := range ps.ConfigSchema() {
			// Start with the model defaults, and if also specified
			// in the user config attrs, they override the model default.
			if v, ok := modelDefaultConfigAttrs[attr]; ok {
				providerAttrs[attr] = v
			}
			if v, ok := userConfigAttrs[attr]; ok {
				providerAttrs[attr] = v
			}
		}
		fields := schema.FieldMap(ps.ConfigSchema(), ps.ConfigDefaults())
		coercedAttrs, err := fields.Coerce(providerAttrs, nil)
		if err != nil {
			return bootstrapConfigs{},
				errors.Annotatef(err, "invalid attribute value(s) for %v cloud", cloud.Type)
		}
		providerAttrs = coercedAttrs.(map[string]any)
	}

	storagePoolAttrs, err := c.storagePool.ReadAttrs(ctx)
	if err != nil {
		return bootstrapConfigs{}, errors.Trace(err)
	}
	var storagePools map[string]storage.Attrs
	if len(storagePoolAttrs) > 0 {
		poolName, _ := storagePoolAttrs[corestorage.BootstrapStoragePoolNameKey].(string)
		if poolName == "" {
			return bootstrapConfigs{}, errors.NotValidf(
				"storage pool requires a %q key to be set",
				corestorage.BootstrapStoragePoolNameKey,
			)
		}
		poolType, _ := storagePoolAttrs[corestorage.BootstrapStoragePoolTypeKey].(string)
		if poolType == "" {
			return bootstrapConfigs{}, errors.NotValidf(
				"storage pool requires a %q key to be set",
				corestorage.BootstrapStoragePoolTypeKey,
			)
		}
		storagePools = make(map[string]storage.Attrs)
		storagePools[poolName] = storagePoolAttrs
	}

	// The "workload-storage" Kubernetes cloud attribute and its
	// --config override were removed in Juju 4.0: workload storage is
	// nominated by scheduling a storage pool for the controller model
	// and setting the storage-default-filesystem-source model config.
	// The key remains accepted (and bootstrap-only) so existing cloud
	// definitions do not leak into model config, but warn so users can
	// migrate to the supported mechanism.
	if cloud.Type == jujucloud.CloudTypeKubernetes {
		// The origins are checked in decreasing order of precedence --
		// command line, cloud, then region -- and the first one carrying a
		// key names it, once.
		origins := []struct {
			description string
			attrs       map[string]any
		}{
			{"the --config workload-storage attribute", userConfigAttrs},
			{fmt.Sprintf("cloud %q", cloud.Name), cloud.Config},
			{fmt.Sprintf("region %q of cloud %q", c.Region, cloud.Name), cloud.RegionConfig[c.Region]},
		}
		for _, origin := range origins {
			if source, ok := origin.attrs[bootstrap.WorkloadStorageKey].(string); ok && source != "" {
				logger.Warningf(context.TODO(),
					"ignoring workload-storage=%q set by %s: the key was removed in Juju 4.0."+
						" Nominate workload storage by scheduling a storage pool and making it the"+
						" default filesystem source, e.g."+
						" --storage-pool name=<pool> --storage-pool type=kubernetes"+
						" --storage-pool storage-class=<class>"+
						" --config storage-default-filesystem-source=<pool>",
					source, origin.description)
				break
			}
		}
		for _, origin := range origins {
			if source, ok := origin.attrs[bootstrap.OperatorStorageKey].(string); ok && source != "" {
				logger.Warningf(context.TODO(),
					"ignoring operator-storage=%q set by %s: the key was removed in Juju 4.0 with"+
						" podspec charms and no longer affects storage provisioning."+
						" Nominate storage for the controller's persistent volume claim and charm"+
						" storage by scheduling a storage pool and making it the default filesystem"+
						" source, e.g."+
						" --storage-pool name=<pool> --storage-pool type=kubernetes"+
						" --storage-pool storage-class=<class>"+
						" --config storage-default-filesystem-source=<pool>",
					source, origin.description)
				break
			}
		}
	}

	bootstrapConfigAttrs := make(map[string]any)
	controllerConfigAttrs := make(map[string]any)
	// Based on the attribute names in clouds.yaml, create
	// a map of shared config for all models on this cloud.
	inheritedControllerAttrs := make(map[string]any)
	for k, v := range cloud.Config {
		switch {
		case bootstrap.IsBootstrapAttribute(k):
			bootstrapConfigAttrs[k] = v
			continue
		case controller.ControllerOnlyAttribute(k):
			controllerConfigAttrs[k] = v
			continue
		}
		inheritedControllerAttrs[k] = v
	}
	// Region config values, for the region to be bootstrapped, from clouds.yaml
	// override what is in the cloud config.
	for k, v := range cloud.RegionConfig[c.Region] {
		switch {
		case bootstrap.IsBootstrapAttribute(k):
			bootstrapConfigAttrs[k] = v
			continue
		case controller.ControllerOnlyAttribute(k):
			controllerConfigAttrs[k] = v
			continue
		}
		inheritedControllerAttrs[k] = v
	}

	// Model defaults are added to the inherited controller attributes.
	// Any command line set model defaults override what is in the cloud config.
	for k, v := range modelDefaultConfigAttrs {
		switch {
		case bootstrap.IsBootstrapAttribute(k):
			return bootstrapConfigs{},
				errors.Errorf("%q is a bootstrap only attribute, and cannot be set as a model-default", k)
		case controller.ControllerOnlyAttribute(k):
			return bootstrapConfigs{},
				errors.Errorf("%q is a controller attribute, and cannot be set as a model-default", k)
		}
		inheritedControllerAttrs[k] = v
	}

	// Start with the model defaults, then add in user config attributes.
	maps.Copy(combinedConfig, modelDefaultConfigAttrs)

	// Store specific attributes are either already specified in model
	// config (but may have been coerced), or were not present. Either way,
	// copy them in.
	logger.Debugf(ctx, "provider attrs: %v", slices.Sorted(maps.Keys(providerAttrs)))
	maps.Copy(combinedConfig, providerAttrs)

	maps.Copy(combinedConfig, inheritedControllerAttrs)

	maps.Copy(combinedConfig, userConfigAttrs)

	// Add in any default attribute values if not already
	// specified, making the recorded bootstrap config
	// immutable to changes in Juju.
	for k, v := range config.ConfigDefaults() {
		if _, ok := combinedConfig[k]; !ok {
			combinedConfig[k] = v
		}
	}

	bootstrapModelConfig := make(map[string]any)
	for k, v := range combinedConfig {
		switch {
		case bootstrap.IsBootstrapAttribute(k):
			bootstrapConfigAttrs[k] = v
		case controller.ControllerOnlyAttribute(k):
			controllerConfigAttrs[k] = v
		default:
			bootstrapModelConfig[k] = v
		}
	}

	bootstrapConfig, err := bootstrap.NewConfig(bootstrapConfigAttrs)
	if err != nil {
		return bootstrapConfigs{}, errors.Annotate(err, "constructing bootstrap config")
	}

	// Pre-process controller attributes.
	if _, ok := controllerConfigAttrs[controller.CAASOperatorImagePath]; ok {
		return bootstrapConfigs{}, fmt.Errorf("%q is no longer supported controller configuration",
			controller.CAASOperatorImagePath)
	}
	if _, ok := controllerConfigAttrs[controller.SystemSSHKeys]; ok {
		return bootstrapConfigs{}, fmt.Errorf("%q is not a user configurable item. Please unset this and continue.", controller.SystemSSHKeys)
	}
	// The API port can't be changed after bootstrap without handing every
	// agent a new address, so for now it isn't configurable at all.
	if _, ok := controllerConfigAttrs[controller.APIPort]; ok {
		return bootstrapConfigs{}, fmt.Errorf("%q is not a user configurable item. The API port is %d, or 443 with %q.",
			controller.APIPort, controller.DefaultAPIPort, controller.AutocertDNSNameKey)
	}
	if v, ok := controllerConfigAttrs[controller.CAASImageRepo]; ok {
		if v, ok := v.(string); ok {
			repoDetails, err := docker.LoadImageRepoDetails(v)
			if err != nil {
				return bootstrapConfigs{}, errors.Annotatef(err, "processing %s", controller.CAASImageRepo)
			}
			controllerConfigAttrs[controller.CAASImageRepo] = repoDetails.Content()
		}
	}

	controllerConfig, err := controller.NewConfig(
		controllerUUID.String(),
		bootstrapConfig.CACert,
		controllerConfigAttrs,
	)
	if err != nil {
		return bootstrapConfigs{}, errors.Annotate(err, "constructing controller config")
	}
	if controllerConfig.AutocertDNSName() != "" {
		// Listen on 443 because it is not usually possible to obtain autocert
		// certificates without listening on port 443.
		controllerConfig[controller.APIPort] = 443
	}

	logger.Debugf(ctx, "preparing controller with config keys: %v",
		slices.Sorted(maps.Keys(bootstrapModelConfig)))

	configs := bootstrapConfigs{
		bootstrapModel:           bootstrapModelConfig,
		controller:               controllerConfig,
		bootstrap:                bootstrapConfig,
		inheritedControllerAttrs: inheritedControllerAttrs,
		userConfigAttrs:          userConfigAttrs,
		storagePools:             storagePools,
	}
	return configs, nil
}

// runInteractive queries the user about bootstrap config interactively at the
// command prompt.
func (c *bootstrapCommand) runInteractive(ctx *cmd.Context) error {
	scanner := bufio.NewScanner(ctx.Stdin)
	clouds, err := assembleClouds()
	if err != nil {
		return errors.Trace(err)
	}
	c.Cloud, err = queryCloud(clouds, lxdnames.DefaultCloud, scanner, ctx.Stdout)
	if err != nil {
		return errors.Trace(err)
	}
	cloud, err := common.CloudByName(c.Cloud)
	if err != nil {
		return errors.Trace(err)
	}

	switch len(cloud.Regions) {
	case 0:
		// No region to choose, nothing to do.
	case 1:
		// If there's just one, don't prompt, just use it.
		c.Region = cloud.Regions[0].Name
	default:
		c.Region, err = queryRegion(c.Cloud, cloud.Regions, scanner, ctx.Stdout)
		if err != nil {
			return errors.Trace(err)
		}
	}

	defName := defaultControllerName(c.Cloud, c.Region)

	name, err := queryName(defName, scanner, ctx.Stdout)
	c.setControllerName(name)
	if err != nil {
		return errors.Trace(err)
	}
	return nil
}

// validateControllerServiceArgs rejects the Kubernetes-only controller
// service configuration on non-Kubernetes controllers. The service type,
// external name and external IPs describe how the controller service is
// exposed on a Kubernetes cluster; they have no meaning for IAAS
// controllers.
func validateControllerServiceArgs(isCAASController bool, cfg bootstrap.Config) error {
	if isCAASController {
		return nil
	}
	if cfg.ControllerServiceType != "" ||
		cfg.ControllerExternalName != "" ||
		len(cfg.ControllerExternalIPs) > 0 {
		return errors.Errorf("%q, %q and %q\nare only allowed for kubernetes controllers",
			bootstrap.ControllerServiceType, bootstrap.ControllerExternalName, bootstrap.ControllerExternalIPs)
	}
	return nil
}

// checkProviderType ensures the provider type is okay.
func checkProviderType(envType string) error {
	featureflag.SetFlagsFromEnvironment(osenv.JujuFeatureFlagEnvKey)
	flag, ok := provisionalProviders[envType]
	if ok && !featureflag.Enabled(flag) {
		msg := `the %q provider is provisional in this version of Juju. To use it anyway, set JUJU_DEV_FEATURE_FLAGS="%s" in your shell model`
		return errors.Errorf(msg, envType, flag)
	}
	return nil
}

// handleBootstrapError is called to clean up if bootstrap fails.
func handleBootstrapError(ctx *cmd.Context, cleanup func() error) {
	ch := make(chan os.Signal, 1)
	ctx.InterruptNotify(ch)
	defer ctx.StopInterruptNotify(ch)
	defer close(ch)
	go func() {
		for range ch {
			// Newline prefix is intentional, so output appears as
			// "^C\nCtrl-C pressed" instead of "^CCtrl-C pressed".
			_, _ = fmt.Fprintln(ctx.GetStderr(), "\nCtrl-C pressed, cleaning up failed bootstrap")
		}
	}()
	logger.Debugf(context.TODO(), "cleaning up after failed bootstrap")
	if err := cleanup(); err != nil {
		logger.Errorf(context.TODO(), "error cleaning up: %v", err)
	}
}

func handleChooseCloudRegionError(ctx *cmd.Context, err error) error {
	if !common.IsChooseCloudRegionError(err) {
		return err
	}
	_, _ = fmt.Fprintf(
		ctx.GetStderr(),
		"%s\n\nSpecify an alternative region, or try %q.\n",
		err, "juju update-public-clouds",
	)
	return cmd.ErrSilent
}

func newStringIfNonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
