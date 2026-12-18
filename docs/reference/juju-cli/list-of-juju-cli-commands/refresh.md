(command-juju-refresh)=
# `juju refresh`
> See also: [deploy](#command-juju-deploy)

## Summary
Refresh an application's charm.

## Usage
```text
juju refresh [options] <application>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--base` |  | Specifies the base to match when picking the charm. |
| `--bind` |  | Configure application endpoint bindings to spaces |
| `--channel` |  | Channel to use when getting the charm from Charmhub |
| `--config` |  | Not applied by refresh; use juju config |
| `--force` | false | Allow the charm to be upgraded on units in an error state |
| `--force-base` | false | Refresh even if the base of the deployed application is not supported by the new charm |
| `--force-units` | false | Refresh all units immediately, even if in error state |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--path` |  | Refresh to a charm located at path |
| `--resource` |  | Resource override in name=value form; repeat for multiple resources |
| `--revision` | -1 | Explicit revision of the charm to refresh to |
| `--storage` |  | Charm storage directives |
| `--switch` |  | Crossgrade to a different charm |
| `--trust` | unset | Not applied by refresh; use juju trust |

## Examples

To refresh the storage constraints for application `foo`:

	juju refresh foo --storage cache=ssd,10G

To refresh the resources for application `foo` using a local file:

	juju refresh foo --resource bar=/some/file.tgz --resource baz=./docs/cfg.xml

To select Charmhub revision 42 of resource `bar` without changing the
charm revision for `foo`, pass the deployed charm revision (7 in this
example). Check the `Rev` column of the application table in `juju status`.

	juju refresh foo --revision 7 --resource bar=42

Where `bar` and `baz` are resources named in the metadata for the `foo` charm.


## Details

With no options, refresh a Charmhub charm to the latest revision in the
application's current channel. An explicit revision can be chosen with the --revision option.

To refresh from a local archive, pass the path to the packaged .charm file
with --path. The archive must declare the name of the current charm. To
switch to a different charm, pass a Charmhub charm name with `--switch`.
Juju checks compatibility with existing relations and storage, but passing
these checks does not guarantee that the application will keep working.

Use `--resource <name>=<value>` to replace a resource declared by the
destination charm. To upload a file resource, pass its local path. For an
OCI image resource, pass a registry image reference or the path to a JSON
or YAML file containing the reference and any pull credentials.

For a Charmhub charm, pass a published resource revision number to select
it, including when replacing previously uploaded content. If you omit
an override for an uploaded resource still declared by the destination
charm, the command keeps the upload.
When refreshing from a local charm archive that adds a resource, supply
its content with this option.

Repeat the option to change more than one resource. Leave out resources
already at the requested Charmhub revision: including one alongside a
changed resource can make the refresh fail.

Resource types and selection: https://canonical.com/juju/docs/juju-cli/latest/reference/resource-charm/

Storage directives use the same format as in `juju deploy`. Juju can change
stored directives when it applies a refresh; it does not resize existing
volumes. Kubernetes does not support changes to the charm's storage definitions.
A refresh that exits as up to date can leave requested storage and bindings
unchanged.

    juju refresh foo --storage cache=ssd,10G

To change an application's configuration or trust, use `juju config` or
`juju trust` separately. Refresh does not apply the config and trust inputs.

The --force-base option skips base compatibility checks. It cannot make an
unavailable Charmhub release resolvable. A charm can still fail on an
unsupported base.

`--switch` and `--path` are mutually exclusive.

`--path` and `--revision` are mutually exclusive.

`--switch` and `--revision` are mutually exclusive.

Use of the `--force-units` option is not generally recommended; units upgraded
while in an error state will not have `upgrade-charm` hooks executed, and may
cause unexpected behavior.

When a refresh applies a change, Juju records it for the application. Use
`juju status` to check the units separately; the refresh result does not
report that all units have finished upgrading.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/
- https://canonical.com/juju/docs/juju-cli/4.1/reference/charm/