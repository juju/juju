// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"strings"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	"github.com/juju/juju/api/client/application"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/network/firewall"
	"github.com/juju/juju/rpc/params"
)

var usageExposeSummary = `
Sets exposure rules for an application.`[1:]

var usageExposeDetails = `
On machine clouds, Juju applies exposure rules to ports opened by the charm.
Without options, this sets a default rule with ` + "`0.0.0.0/0`" + ` and ` + "`::/0`" + `.
The provider determines whether IPv6 rules are applied. On Kubernetes, the
Service's open ports are managed separately from these source restrictions.

To set the default rule for apache2:

    juju expose apache2

Use ` + "`--endpoints`" + ` to set rules for a comma-delimited list of endpoints.
For example, to set a rule for the ` + "`www`" + ` endpoint:

    juju expose apache2 --endpoints www

To make the selected set of ports accessible by specific CIDRs, the ` + "`--to-cidrs`" + `
option may be used with a comma-delimited list of CIDR values. For example:

    juju expose apache2 --to-cidrs 10.0.0.0/24,192.168.1.0/24

To make the selected set of ports accessible by specific spaces, the ` + "`--to-spaces`" + `
option may be used with a comma-delimited list of space names. For example:

    juju expose apache2 --to-spaces public

Combine the options to set different rules for different endpoints.
For example, set the default rule and a CIDR rule for the ` + "`logs`" + ` endpoint:

    juju expose apache2
    juju expose apache2 --endpoints logs --to-cidrs 10.0.0.0/24

Each invocation replaces the rule for the same endpoint name. If the
` + "`apache2`" + ` application has a ` + "`logs`" + ` endpoint, the second successful command
replaces its rule with one for ` + "`192.168.0.0/24`" + `. If another rule covers the
same port, it may still allow access from other sources.

    juju expose apache2 --endpoints logs --to-cidrs 10.0.0.0/24
    juju expose apache2 --endpoints logs --to-cidrs 192.168.0.0/24

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/

`[1:]

const example = `
To expose an application:

    juju expose apache2

To expose an application to one or multiple spaces:

    juju expose apache2 --to-spaces public

To expose an application to one or multiple endpoints:

    juju expose apache2 --endpoints logs

To expose an application to one or multiple CIDRs:

    juju expose apache2 --to-cidrs 10.0.0.0/24
`

// NewExposeCommand returns a command to expose applications.
func NewExposeCommand() modelcmd.ModelCommand {
	return modelcmd.Wrap(&exposeCommand{})
}

// exposeCommand is responsible exposing applications.
type exposeCommand struct {
	modelcmd.ModelCommandBase

	api ApplicationExposeAPI

	ApplicationName      string
	ExposedEndpointsList string
	ExposeToSpacesList   string
	ExposeToCIDRsList    string
}

func (c *exposeCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "expose",
		Args:     "<application name>",
		Purpose:  usageExposeSummary,
		Doc:      usageExposeDetails,
		Examples: example,
		SeeAlso: []string{
			"unexpose",
		},
	})
}

func (c *exposeCommand) SetFlags(f *gnuflag.FlagSet) {
	c.ModelCommandBase.SetFlags(f)
	f.StringVar(&c.ExposedEndpointsList, "endpoints", "", "Set rules for this comma-delimited list of endpoints")
	f.StringVar(&c.ExposeToSpacesList, "to-spaces", "", "Allow sources in these comma-delimited spaces on machine clouds")
	f.StringVar(&c.ExposeToCIDRsList, "to-cidrs", "", "Allow these comma-delimited CIDRs on machine clouds")
}

func (c *exposeCommand) Init(args []string) error {
	if len(args) == 0 {
		return errors.New("no application name specified")
	}
	c.ApplicationName = args[0]
	return cmd.CheckEmpty(args[1:])
}

// ApplicationExposeAPI is used to expose and unexpose applicatios.
type ApplicationExposeAPI interface {
	Close() error
	Expose(ctx context.Context, applicationName string, exposedEndpoints map[string]params.ExposedEndpoint) error
	Unexpose(ctx context.Context, applicationName string, exposedEndpoints []string) error
}

func (c *exposeCommand) getAPI(ctx context.Context) (ApplicationExposeAPI, error) {
	if c.api != nil {
		return c.api, nil
	}
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return application.NewClient(root), nil
}

// Run changes the juju-managed firewall to expose any
// ports that were also explicitly marked by units as open.
func (c *exposeCommand) Run(ctx *cmd.Context) error {
	client, err := c.getAPI(ctx)
	if err != nil {
		return err
	}
	defer client.Close()

	exposedEndpoints := c.buildExposedEndpoints()
	return block.ProcessBlockedError(client.Expose(ctx, c.ApplicationName, exposedEndpoints), block.BlockChange)
}

func (c *exposeCommand) buildExposedEndpoints() map[string]params.ExposedEndpoint {
	endpoints := splitCommaDelimitedList(c.ExposedEndpointsList)
	spaces := splitCommaDelimitedList(c.ExposeToSpacesList)
	cidrs := splitCommaDelimitedList(c.ExposeToCIDRsList)

	if len(endpoints)+len(spaces)+len(cidrs) == 0 {
		// No granular expose params required
		return nil
	}

	var allNetworkCIDRCount int
	for _, cidr := range cidrs {
		if cidr == firewall.AllNetworksIPV4CIDR || cidr == firewall.AllNetworksIPV6CIDR {
			allNetworkCIDRCount++
		}
	}

	if len(endpoints) == 0 && len(spaces) == 0 && len(cidrs) == allNetworkCIDRCount {
		// No granular expose params required; this is equivalent
		// to "juju expose <application>"
		return nil
	}

	expDetails := make(map[string]params.ExposedEndpoint)
	if len(endpoints) == 0 {
		// If no endpoints are specified, this applies to all ("") endpoints
		endpoints = append(endpoints, "")
	}

	for _, epName := range endpoints {
		expDetails[epName] = params.ExposedEndpoint{
			ExposeToSpaces: spaces,
			ExposeToCIDRs:  cidrs,
		}
	}

	return expDetails
}

func splitCommaDelimitedList(list string) []string {
	var items []string
	for token := range strings.SplitSeq(list, ",") {
		token = strings.TrimSpace(token)
		if len(token) == 0 {
			continue
		}
		items = append(items, token)
	}
	return items
}
