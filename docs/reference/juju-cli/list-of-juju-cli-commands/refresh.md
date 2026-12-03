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
| `--config` |  | Either a path to yaml-formatted application config file or a key=value pair  |
| `--force` | false | Allow the charm to be upgraded on units in an error state |
| `--force-base` | false | Refresh even if the base of the deployed application is not supported by the new charm |
| `--force-units` | false | Refresh all units immediately, even if in error state |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--path` |  | Refresh to a charm located at path |
| `--resource` |  | Resource to be uploaded to the controller |
| `--revision` | -1 | Explicit revision of current charm. This will implicitly change the resource revision to the one released with the specified charm revision. To override that use --resource |
| `--storage` |  | Charm storage directives |
| `--switch` |  | Crossgrade to a different charm |
| `--trust` | unset | Allows charm to run hooks that require access credentials |

## Examples

To refresh the storage constraints for application `foo`:

	juju refresh foo --storage cache=ssd,10G

To refresh the application config from a file for application `foo`:

	juju refresh foo --config config.yaml

To refresh the resources for application `foo` using a local file:

	juju refresh foo --resource bar=/some/file.tgz --resource baz=./docs/cfg.xml

To pin a resource to a specific Charmhub revision:

	juju refresh foo --resource bar=42

Where `bar` and `baz` are resources named in the metadata for the `foo` charm.


## Details

With no options, refresh a Charmhub charm to the latest revision in the
application's current channel. An explicit revision can be chosen with the --revision option.

To refresh from a local archive, pass the path to the packaged .charm file
with --path. The archive must declare the name of the current charm. To
switch to a different charm, pass a Charmhub charm name with --switch.

Resources may be uploaded at upgrade time by specifying the `--resource` option.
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

Upload a local file:

	b. a path to the local file for your private OCI image as well as the
	username and password required to access the private OCI image.
	Caveat: If you choose this, you will not be able to go back to using a
	resource from Charmhub.

Pin a resource to a specific Charmhub revision:

    juju refresh foo --resource bar=42

Note: If multiple resources are needed, repeat the option.

Storage directives may be added or updated at upgrade time by specifying
the `--storage` option, with the same format as specified in `juju deploy`.
If new required storage is added by the new charm revision, then you must
specify directives or the defaults will be applied.

    juju refresh foo --storage cache=ssd,10G

Charm settings may be added or updated at upgrade time by specifying the
`--config` option, pointing to a `YAML`-encoded application config file.

    juju refresh foo --config config.yaml

The --force-base option skips base compatibility checks. It cannot make an
unavailable Charmhub release resolvable. A charm can still fail on an
unsupported base.

The new charm may also need to be granted access to trusted credentials.
Use `--trust` to grant such access.
Or use `--trust=false` to revoke such access.

`--switch` and `--path` are mutually exclusive.

`--path` and `--revision` are mutually exclusive.

`--switch` and `--revision` are mutually exclusive.

Use of the `--force-units` option is not generally recommended; units upgraded
while in an error state will not have `upgrade-charm` hooks executed, and may
cause unexpected behavior.

### Behavior on machines vs. Kubernetes

On machines, charm upgrades happen at the same time on all units of an application.
However, on Kubernetes, because Juju deploys applications as `StatefulSets`
with rolling updates, charm upgrades happen sequentially, unit by unit.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/charm/