(command-juju-add-cloud)=
# `juju add-cloud`
> See also: [clouds](#command-juju-clouds), [update-cloud](#command-juju-update-cloud), [remove-cloud](#command-juju-remove-cloud), [update-credential](#command-juju-update-credential)

## Summary
Add a cloud definition to Juju.

## Usage
```text
juju add-cloud [options] [<cloud name> [<cloud definition file>]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--credential` |  | Credential to use for new cloud |
| `-f`, `--file` |  | The path to a cloud definition file |
| `--force` | false | Force add cloud to the controller |
| `--target-controller` |  | The name of a JAAS managed controller to add a cloud to |

## Examples

Enter a definition interactively on this client:

    juju add-cloud --client

Add a definition from a file on this client:

    juju add-cloud --client mycloud ./mycloud.yaml

Register a local definition on an existing controller and select a credential to upload:

    juju add-cloud --controller mycontroller mycloud --credential mycred


## Details

Add a machine cloud definition interactively or supply a YAML file as
the second argument or with `--file`. The name selects the matching
entry in the file; you can omit the name with `--file` if the file
contains one definition.

Use `--client` to add a definition on this client or
`--controller <controller>` to register one on a controller. You can
combine the flags to request both operations. With neither flag, the
interactive command prompts when a destination needs to be selected.
Specify the target explicitly when running non-interactively.

A controller-only invocation can reuse a definition already on this
client, by name. To replace a local definition, use `update-cloud`.

The YAML file is a mapping of cloud names to definitions. For example:

    clouds:                           # mandatory
      mycloud:                        # <cloud name> argument
        type: openstack
        auth-types: [ userpass ]
        regions:
          london:
            endpoint: https://london.mycloud.com:35574/v3.0/

For cloud files, region endpoint fields left unset inherit their values
from the cloud-level fields.

When adding to a controller, specify `--credential` to select a
local credential to upload. Juju can also select a credential from the
local store. If no credential is selected or the upload fails after
adding the cloud, add the credential separately.

`--force` bypasses the controller's cloud compatibility check.
Check the controller's cloud list after adding: a duplicate name or
an incompatible type can be reported without failing the command.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/