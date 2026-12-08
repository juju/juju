(command-juju-deploy)=
# `juju deploy`
> See also: [integrate](#command-juju-integrate), [add-unit](#command-juju-add-unit), [config](#command-juju-config), [expose](#command-juju-expose), [constraints](#command-juju-constraints), [refresh](#command-juju-refresh), [set-constraints](#command-juju-set-constraints), [spaces](#command-juju-spaces), [charm-resources](#command-juju-charm-resources)

## Summary
Deploys a new application or bundle.

## Usage
```text
juju deploy [options] <charm or bundle> [<application name>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--attach-storage` |  | Specify comma-separated compatible storage IDs for a single new machine unit. |
| `--base` |  | The base on which to deploy |
| `--bind` |  | Configure application endpoint bindings to spaces |
| `--channel` |  | Channel to use when deploying a charm or bundle from Charmhub |
| `--config` |  | Either a path to yaml-formatted application config file or a key=value pair  |
| `--constraints` | [] | Set application constraints |
| `--device` |  | Charm device constraints |
| `--dry-run` | false | Preview a Charmhub charm or bundle; ignored on local charms |
| `--force` | false | Allow a charm/bundle to be deployed by bypassing checks such as supported base requirements |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--map-machines` |  | Specify the existing machines to use for bundle deployments |
| `-n`, `--num-units` | 1 | Number of application units to deploy for principal charms |
| `--overlay` |  | Bundles to overlay on the primary bundle, applied in order |
| `--resource` |  | Resource to be uploaded to the controller |
| `--revision` | -1 | The charm revision to deploy. This will implicitly change the resource revision to the one released with the specified charm revision. To override that use --resource |
| `--storage` |  | Charm storage directives |
| `--to` |  | (Machine models only) Specify a comma-separated list of placement directives. If the length of this list is less than `-n`, the remaining units will be added in the default way (i.e., to new machines). |
| `--trust` | false | Allows charm to run hooks that require access credentials |

## Examples

Deploy to a new machine:

    juju deploy apache2

Deploy to machine 23:

    juju deploy mysql --to 23

Deploy to a new LXD container on a new machine:

    juju deploy mysql --to lxd

Deploy to a new LXD container on machine 25:

    juju deploy mysql --to lxd:25

Deploy to LXD container 3 on machine 24:

    juju deploy mysql --to 24/lxd/3

Deploy 2 units, one on machine 3 and one to a new LXD container on machine 5:

    juju deploy mysql -n 2 --to 3,lxd:5

Deploy 3 units, one on machine 3 and the remaining two on new machines:

    juju deploy mysql -n 3 --to 3

Deploy to a machine with at least 8 GiB of memory:

    juju deploy postgresql --constraints mem=8G

Deploy using the LXD storage pool with one 3 GiB volume:

	juju deploy postgresql --storage pgdata=lxd,1,3G

Deploy to a specific availability zone (provider-dependent):

    juju deploy mysql --to zone=us-east-1a

Deploy to a specific MAAS node:

    juju deploy mysql --to host.maas

Deploy to a machine that is in the 'dmz' network space but not in either the
'cms' nor the 'database' spaces:

    juju deploy haproxy -n 2 --constraints spaces=dmz,^cms,^database

Record a request for one GPU on a charm that declares the miner device:

    juju deploy mycharm --device miner=1,nvidia.com/gpu

Record a request for two GPUs with an attribute on a charm that declares the twingpu device:

    juju deploy mycharm --device \
       twingpu=2,nvidia.com/gpu,gpu=nvidia-tesla-p100

Deploy with specific resources:

    juju deploy foo --resource bar=/some/file.tgz --resource baz=./docs/cfg.xml


## Details

For a single principal charm, `-n` sets a positive initial unit count (default 1).
For a local subordinate charm, leave the count at one and omit placement and
constraints: the client requests zero independent units.

A charm or bundle can be referred to by its simple name and a base, revision,
or channel can optionally be specified:

    juju deploy postgresql
    juju deploy ch:postgresql --base ubuntu@22.04
    juju deploy ch:postgresql --channel edge
    juju deploy ch:ubuntu --revision 17 --channel edge

All the above deployments use remote charms found in Charmhub, denoted by the
`ch:` prefix.  Remote charms with no prefix will be deployed from Charmhub.

If a channel is specified, it will be used as the source for looking up the
charm or bundle from Charmhub. When used in a bundle deployment context,
the specified channel is only used for retrieving the bundle and is ignored when
looking up the charms referenced by the bundle. However, each charm within a
bundle is allowed to explicitly specify the channel used to look it up.

If a revision is specified, a channel must also be specified for Charmhub charms
and bundles.  The charm will be deployed with revision.  The channel will be used
when refreshing the application in the future.

A local charm may be deployed by giving the path to its directory:

    juju deploy /path/to/charm
    juju deploy /path/to/charm --base ubuntu@22.04

You will need to be explicit if there is an ambiguity between a local and a
remote charm:

  juju deploy ./postgresql.charm
  juju deploy ch:postgresql

A local charm may be deploy by giving the path to the charm package:

   juju deploy /path/to/example.charm

A charm package is created with charmcraft pack command.

A bundle can be expressed similarly to a charm:

    juju deploy mediawiki-single
    juju deploy ch:mediawiki-single

A local bundle may be deployed by specifying the path to its YAML file:

    juju deploy /path/to/bundle.yaml

For bundles, set application options such as configuration and constraints
in the bundle YAML. The following flags apply only to single charms:
`--bind`, `--config`, `--constraints`, `--num-units` (`-n`), `--base`,
`--to`, `--resource`, and `--attach-storage`.

Use `--overlay` and `--map-machines` only when deploying a bundle.

If a bundle marks applications as requiring trust, use `--trust` to consent.
This requests trust for the marked new applications, not every application
in the bundle.

Use `--dry-run` with a Charmhub charm to resolve the deployment without
creating the application. This does not run all create-time checks. With a
bundle it lists the planned changes without applying them. With a local charm
file or an already uploaded local charm, the flag is ignored and the command
attempts to deploy.

An 'application name' provides an alternate name for the application. It works
only for charms; it is silently ignored for bundles (although the same can be
done at the bundle file level). Such a name must consist only of lower-case
letters (a-z), numbers (0-9), and single hyphens (-). The name must begin with
a letter and not have a group of all numbers follow a hyphen:

- Valid:  `myappname`, `custom-app`, `app2-scat-23skidoo`
- Invalid: `myAppName`, `custom--app`, `app2-scat-23`, `areacode-555-info`

Use `--constraints` to specify application requirements for provisioning.

Use `--storage` to override a storage request declared by the charm.
Use `<storage-name>=<directive>` for a single charm, or
`<application>:<storage-name>=<directive>` for a new bundle application.
If you specify a pool, a size, or both without a count, Juju requests one
storage instance.

On a machine model, `--attach-storage` reuses existing storage for one unit.
The storage must be alive, unattached and compatible with the charm and the
unit's machine. A storage ID does not select a machine. A Charmhub preview
does not check attachment eligibility.

Use `--device` to record a request for a device name declared by the charm.
For a new bundle application, prefix the device name with the application name
and a colon. A device type alone requests one device. To supply attributes, use
the form `<label>=<count>,<type>,<key>=<value>[;<key>=<value>...]`
and quote the value if it contains semicolons. A recorded device request does
not add GPU resource requests for it to the Kubernetes pod.

Use `--config` with one YAML file and/or one or more inline key=value pairs.
For a Charmhub charm, key the file by the explicit application name if given,
or by the name component of the charm reference otherwise. For a local charm,
use the application name. The YAML below illustrates the shape of mycfg.yaml.
Replace the example keys and values with ones the selected charm revision accepts:

    mediawiki:
      name: my media wiki
      debug: true

Then run:

    juju deploy mediawiki --config mycfg.yaml

For the following examples, use a selected charm revision that accepts the
named options and values.

Set one option inline:

    juju deploy mediawiki --config name='my media wiki'

Repeat the flag to set multiple options:

    juju deploy mediawiki --config name='my media wiki' --config debug=true

For ordinary charm options, an inline value overrides the file, regardless
of flag order:

    juju deploy mediawiki --config name='my media wiki' --config mycfg.yaml

When inline pairs repeat the same key, the last inline value wins:

    juju deploy mediawiki --config name='a media wiki' --config name='my wiki'

To read one value from a file, use `key=@path`. If the selected charm
declares the name option and wiki-name.txt contains a valid value for it:

    juju deploy mediawiki --config name=@wiki-name.txt

Use the `--resource` option to specify the resources you want to use for your charm.
The format is

    --resource <resource name>=<resource>

where the resource name is the name from the `metadata.yaml` file of the charm
and where, depending on the type of the resource, the resource can be specified
as follows:

- If the resource is type `file`, you can specify it by providing one of the following:

    a. the resource revision number.

    b. a path to a local file. Caveat: If you choose this, you will not be able
	 to go back to using a resource from Charmhub.

- If the resource is type `oci-image`, you can specify it by providing one of the following:

    a. the resource revision number.

	b. a path to the local file for your private OCI image as well as the
	username and password required to access the private OCI image.
	Caveat: If you choose this, you will not be able to go back to using a
	resource from Charmhub.

    c. a link to a public OCI image. Caveat: If you choose this, you will not be
	 able to go back to using a resource from Charmhub.


Note: If multiple resources are needed, repeat the option.

If a local charm on Kubernetes declares OCI image resources, supply them
explicitly, even when reusing an already-uploaded charm.


On a machine model use `--to` to supply an ordered list of targets for the
initial units of a single charm. Use `juju status` to find existing machine
and container IDs. A target can also request a new container or pass a
provider-specific directive such as `zone`. Units without a target get new
machines. Extra targets are not assigned to a unit, but Charmhub deployment
may still check machines in the list while selecting a platform. Kubernetes
models do not accept `--to`.

For a single charm, use `--base` to request a base. For a Charmhub charm
on existing machines, the request must match their platform; if you omit
it, Juju uses their platform instead of the model default. For bundles,
set `base` per application or `default-base` in the bundle;
`--base` is not a bundle option. If neither field is set, the bundle
planner can select a base from a local charm archive.

If the base is still unspecified, Juju uses the model's explicit
`default-base` if set. Otherwise Juju prefers its default Ubuntu LTS if
the charm supports it, then the first charm base that Juju supports.

When deploying a machine-model bundle, use `--map-machines=existing` to reuse
matching top-level machine IDs. Add explicit `bundle-id=existing-id` mappings
to override particular matches:

    juju deploy mybundle --map-machines=existing,3=4

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/