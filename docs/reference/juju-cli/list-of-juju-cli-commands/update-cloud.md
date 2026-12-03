(command-juju-update-cloud)=
# `juju update-cloud`
> See also: [add-cloud](#command-juju-add-cloud), [remove-cloud](#command-juju-remove-cloud), [clouds](#command-juju-clouds)

## Summary
Updates cloud information available to Juju.

## Usage
```text
juju update-cloud [options] <cloud name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `-f`, `--file` |  | The path to a cloud definition file |

## Examples

Replace the controller definition from a file:

    juju update-cloud --controller mycontroller mymaas -f ./maas.yaml

Replace the controller definition from this client's copy:

    juju update-cloud --controller mycontroller mymaas

Write the definition from a file to this client:

    juju update-cloud --client mymaas -f ./maas.yaml


## Details

Pass `--file` to use a complete cloud definition from a YAML
file. Use `--client` to write it to the client or
`--controller <controller>` to replace the controller definition.
If you target the controller without a file, Juju uses the client's
existing definition.

With both targets and a file, the client change can succeed even if the
controller rejects its replacement.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/