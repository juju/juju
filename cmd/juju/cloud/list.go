// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package cloud

import (
	"context"
	"io"
	"maps"
	"sort"
	"strings"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"

	cloudapi "github.com/juju/juju/api/client/cloud"
	"github.com/juju/juju/api/jujuclient"
	jujucloud "github.com/juju/juju/cloud"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/output"
	internallogger "github.com/juju/juju/internal/logger"
)

var logger = internallogger.GetLogger("juju.cmd.juju.cloud")

type listCloudsCommand struct {
	modelcmd.OptionalControllerCommand
	out cmd.Output

	listCloudsAPIFunc func(ctx context.Context) (ListCloudsAPI, error)

	all            bool
	showAllMessage bool
}

// listCloudsDoc is multi-line since we need to use ` to denote
// commands for ease in markdown.
var listCloudsDoc = `
Display the fundamental properties for each cloud known to Juju: name, number of regions,
number of registered credentials, default region, type, etc.

Use ` + "`--client`" + ` to list clouds known to this client or
` + "`--controller <controller>`" + ` to list clouds on a named controller.
With neither flag, the command queries the client and the current controller,
if one is selected. Use both flags with ` + "`--format tabular`" + ` to compare
the client with a named controller. In JSON or YAML output the controller
entry takes precedence when the same cloud name exists on both sides.

The default client list omits public clouds that have no registered client
credentials. Use ` + "`--all`" + ` to include them. This option does not
change which clouds you can see on a controller.

The client list can include public, personal and built-in clouds. A local
LXD installation can appear as ` + "`localhost`" + ` and MicroK8s as ` + "`microk8s`" + `.

The command also requests details for the clouds the controller lists.
If that step fails, the command does not print that controller's clouds.

This command's default output format is ` + "`tabular`" + `. Use ` + "`json`" + ` and ` + "`yaml`" + ` for
machine-readable output.

Cloud metadata sometimes changes, e.g., providers add regions. Use the ` + "`update-public-clouds`" + `
command to update public clouds or ` + "`update-cloud`" + ` to update other clouds.
Use the ` + "`regions`" + ` command to list a cloud's regions.
Use the ` + "`show-cloud`" + ` command to get more detail, such as regions and endpoints.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/

`

const listCloudsExamples = `
    juju clouds
    juju clouds --format yaml
    juju clouds --controller mycontroller
    juju clouds --controller mycontroller --client
    juju clouds --client
`

type ListCloudsAPI interface {
	Clouds(ctx context.Context) (map[names.CloudTag]jujucloud.Cloud, error)
	CloudInfo(ctx context.Context, tags []names.CloudTag) ([]cloudapi.CloudInfo, error)
	Close() error
}

// NewListCloudsCommand returns a command to list cloud information.
func NewListCloudsCommand() cmd.Command {
	store := jujuclient.NewFileClientStore()
	c := &listCloudsCommand{
		OptionalControllerCommand: modelcmd.OptionalControllerCommand{
			Store:    store,
			ReadOnly: true,
		},
	}
	c.listCloudsAPIFunc = c.cloudAPI

	return modelcmd.WrapBase(c)
}

func (c *listCloudsCommand) cloudAPI(ctx context.Context) (ListCloudsAPI, error) {
	root, err := c.NewAPIRoot(ctx, c.Store, c.ControllerName, "")
	if err != nil {
		return nil, errors.Trace(err)
	}
	return cloudapi.NewClient(root), nil

}

func (c *listCloudsCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "clouds",
		Purpose:  "Lists clouds available to Juju.",
		Doc:      listCloudsDoc,
		Examples: listCloudsExamples,
		SeeAlso: []string{
			"add-cloud",
			"credentials",
			"controllers",
			"regions",
			"default-credential",
			"default-region",
			"show-cloud",
			"update-cloud",
			"update-public-clouds",
		},
		Aliases: []string{"list-clouds"},
	})
}

func (c *listCloudsCommand) SetFlags(f *gnuflag.FlagSet) {
	c.OptionalControllerCommand.SetFlags(f)
	if !c.Embedded {
		f.BoolVar(&c.all, "all", false, "Include public client clouds without registered credentials")
	}
	c.out.AddFlags(f, "tabular", map[string]cmd.Formatter{
		"yaml": cmd.FormatYaml,
		"json": cmd.FormatJson,
		"tabular": func(writer io.Writer, value any) error {
			return formatCloudsTabular(writer, value, c.Embedded)
		},
	})
}

func (c *listCloudsCommand) getCloudList(ctx context.Context) (*cloudList, error) {
	var returnErr error
	accumulateErrors := func(err error) {
		if returnErr != nil {
			returnErr = errors.New(strings.Join([]string{err.Error(), returnErr.Error()}, "\n"))
			return
		}
		returnErr = err
	}

	details := newCloudList()
	if c.Client {
		if d, err := listLocalCloudDetails(c.Store); err != nil {
			accumulateErrors(errors.Annotate(err, "could not get local clouds"))
		} else {
			details = d
		}
	}

	if c.ControllerName != "" {
		remotes := func() error {
			api, err := c.listCloudsAPIFunc(ctx)
			if err != nil {
				return errors.Trace(err)
			}
			defer api.Close()
			controllerClouds, err := api.Clouds(ctx)
			if err != nil {
				return errors.Trace(err)
			}
			tags := make([]names.CloudTag, len(controllerClouds))
			i := 0
			for _, cloud := range controllerClouds {
				tags[i] = names.NewCloudTag(cloud.Name)
				i++
			}
			cloudInfos, err := api.CloudInfo(ctx, tags)
			if err != nil {
				return errors.Trace(err)
			}
			for _, cloud := range cloudInfos {
				cloudDetails := makeCloudDetailsForUser(c.Store, cloud)
				details.remote[cloud.Name] = cloudDetails
			}
			return nil
		}
		if err := remotes(); err != nil {
			accumulateErrors(errors.Annotatef(err, "could not get clouds from controller %q", c.ControllerName))
		}
	}
	c.showAllMessage = !c.Embedded && details.filter(c.all)
	return details, returnErr
}

func (c *listCloudsCommand) Run(ctxt *cmd.Context) error {
	if err := c.MaybePrompt(ctxt, "list clouds from"); err != nil {
		return errors.Trace(err)
	}

	details, listErr := c.getCloudList(ctxt) // error checked below, after printing out best-effort results
	if c.showAllMessage {
		if details.len() != 0 {
			ctxt.Infof("Only clouds with registered credentials are shown.")
		} else {
			ctxt.Infof("No clouds with registered credentials to show.")
		}
		ctxt.Infof("There are more clouds, use --all to see them.")
	}
	var result any
	switch c.out.Name() {
	case "yaml", "json":
		clouds := details.all()
		for _, cloud := range clouds {
			cloud.CloudType = displayCloudType(cloud.CloudType)
		}
		result = clouds
	default:
		result = details
	}
	err := c.out.Write(ctxt, result)
	if err != nil {
		return errors.Trace(err)
	}
	return listErr
}

type cloudList struct {
	public   map[string]*CloudDetails
	builtin  map[string]*CloudDetails
	personal map[string]*CloudDetails
	remote   map[string]*CloudDetails
}

func newCloudList() *cloudList {
	return &cloudList{
		make(map[string]*CloudDetails),
		make(map[string]*CloudDetails),
		make(map[string]*CloudDetails),
		make(map[string]*CloudDetails),
	}
}

func (c *cloudList) len() int {
	return len(c.personal) + len(c.builtin) + len(c.public) + len(c.remote)
}

func (c *cloudList) all() map[string]*CloudDetails {
	if len(c.personal) == 0 && len(c.builtin) == 0 && len(c.public) == 0 && len(c.remote) == 0 {
		return nil
	}

	result := make(map[string]*CloudDetails)
	addAll := func(someClouds map[string]*CloudDetails) {
		maps.Copy(result, someClouds)
	}

	addAll(c.public)
	addAll(c.builtin)
	addAll(c.personal)
	addAll(c.remote)
	return result
}

func (c *cloudList) local() map[string]*CloudDetails {
	if len(c.personal) == 0 && len(c.builtin) == 0 && len(c.public) == 0 {
		return nil
	}

	result := make(map[string]*CloudDetails)
	addAll := func(someClouds map[string]*CloudDetails) {
		maps.Copy(result, someClouds)
	}

	addAll(c.public)
	addAll(c.builtin)
	addAll(c.personal)
	return result
}

func (c *cloudList) filter(all bool) bool {
	if all {
		return false
	}
	if len(c.personal) == 0 && len(c.builtin) == 0 && len(c.public) == 0 && len(c.remote) == 0 {
		return false
	}

	result := false
	examine := func(someClouds map[string]*CloudDetails) {
		for name, cloud := range someClouds {
			if cloud.CredentialCount == 0 {
				result = true
				delete(someClouds, name)
			}
		}
	}

	examine(c.public)
	return result
}

func clientPublicClouds() (map[string]jujucloud.Cloud, error) {
	clouds, _, err := jujucloud.PublicCloudMetadata(jujucloud.JujuPublicCloudsPath())
	if err != nil {
		return nil, errors.Trace(err)
	}
	return clouds, nil
}

func listLocalCloudDetails(store jujuclient.CredentialGetter) (*cloudList, error) {
	clouds, err := clientPublicClouds()
	if err != nil {
		return nil, errors.Trace(err)
	}
	details := newCloudList()
	for name, cloud := range clouds {
		cloudDetails := makeCloudDetails(store, cloud)
		details.public[name] = cloudDetails
	}

	// Add in built in clouds like localhost (lxd).
	builtinClouds, err := common.BuiltInClouds()
	if err != nil {
		return details, errors.Trace(err)
	}
	for name, cloud := range builtinClouds {
		cloudDetails := makeCloudDetails(store, cloud)
		cloudDetails.Source = "built-in"
		details.builtin[name] = cloudDetails
	}

	personalClouds, err := jujucloud.PersonalCloudMetadata()
	if err != nil {
		return details, errors.Trace(err)
	}
	for name, cloud := range personalClouds {
		cloudDetails := makeCloudDetails(store, cloud)
		cloudDetails.Source = "local"
		details.personal[name] = cloudDetails
		// Delete any built-in or public clouds with same name.
		delete(details.builtin, name)
		delete(details.public, name)
	}

	return details, nil
}

// formatCloudsTabular writes a tabular summary of cloud information.
func formatCloudsTabular(writer io.Writer, value any, embedded bool) error {
	clouds, ok := value.(*cloudList)
	if !ok {
		return errors.Errorf("expected value of type %T, got %T", clouds, value)
	}

	tw := output.TabWriter(writer)
	w := output.Wrapper{tw}
	w.SetColumnAlignRight(1)

	cloudNamesSorted := func(someClouds map[string]*CloudDetails) []string {
		var cloudNames []string
		for name := range someClouds {
			cloudNames = append(cloudNames, name)
		}
		sort.Strings(cloudNames)
		return cloudNames
	}

	printClouds := func(someClouds map[string]*CloudDetails, showTail bool) {
		cloudNames := cloudNamesSorted(someClouds)

		for _, name := range cloudNames {
			info := someClouds[name]
			defaultRegion := info.DefaultRegion
			if defaultRegion == "" {
				if len(info.Regions) > 0 {
					defaultRegion = info.RegionsMap[info.Regions[0].Key.(string)].Name
				}
			}
			description := info.CloudDescription
			if len(description) > 40 {
				description = description[:39]
			}
			w.Print(name, len(info.Regions), defaultRegion, displayCloudType(info.CloudType))
			if showTail {
				w.Println(info.CredentialCount, info.Source, description)
			} else {
				w.Println()
			}
		}
	}
	var hasRemotes bool
	if len(clouds.remote) > 0 {
		w.Println("\nClouds available on the controller:")
		w.Println("Cloud", "Regions", "Default", "Type")
		printClouds(clouds.remote, false)
		hasRemotes = true
	}
	if localClouds := clouds.local(); !embedded && len(localClouds) > 0 {
		if !hasRemotes {
			w.Println("You can bootstrap a new controller using one of these clouds...")
		}
		w.Println("\nClouds available on the client:")
		w.Println("Cloud", "Regions", "Default", "Type", "Credentials", "Source", "Description")
		printClouds(localClouds, true)
	}
	tw.Flush()
	return nil
}

func displayCloudType(in string) string {
	if in == "kubernetes" {
		return "k8s"
	}
	return in
}
