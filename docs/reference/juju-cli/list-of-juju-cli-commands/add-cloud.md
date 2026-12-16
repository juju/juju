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

    juju add-cloud
    juju add-cloud --force
    juju add-cloud mycloud ~/mycloud.yaml
    juju add-cloud --controller mycontroller mycloud
    juju add-cloud --controller mycontroller mycloud --credential mycred
    juju add-cloud --client mycloud ~/mycloud.yaml


## Details

When invoked without arguments, `add-cloud` begins an interactive session
for entering a machine cloud definition. A controller-only invocation can also
reuse a definition already on this client by name.

A cloud definition can be provided in a YAML file as a positional argument or
with `--file` (`-f`). The name selects the matching entry.
With `--file`, you can omit the name if the file contains one definition.

Use `--client` to add a definition on this client or
`--controller <controller>` to register one on a controller. You can
combine the flags to request both operations. With neither flag, the command
prompts when a destination needs to be selected. Specify the target explicitly
when the command's input is piped.

A cloud definition file has the following YAML format:

    clouds:                           # mandatory
      mycloud:                        # <cloud name> argument
        type: openstack
        auth-types: [ userpass ]
        regions:
          london:
            endpoint: https://london.mycloud.com:35574/v3.0/

When a cloud added to a controller requires a credential, Juju attempts to
upload one from the client. Use `--credential` to select it explicitly.
If Juju cannot select or upload the credential, use `add-credential`
to add it separately.

`--force` bypasses the controller's cloud compatibility check.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/