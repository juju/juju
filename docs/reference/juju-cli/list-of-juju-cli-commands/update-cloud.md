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

    juju update-cloud mymaas -f path/to/maas.yaml
    juju update-cloud mymaas -f path/to/maas.yaml --controller mycontroller
    juju update-cloud mymaas --controller mycontroller
    juju update-cloud mymaas --client --controller mycontroller -f path/to/maas.yaml
    juju update-cloud mymaas --client -f path/to/maas.yaml


## Details

Replace a cloud definition on this client and/or on a controller.

To replace the definition from a file, pass the cloud name and a complete
YAML definition with `-f`.

Use the `--controller` option to update a cloud on a controller.
Without a file, the controller update uses the definition from this client.

Use the `--client` option to update the cloud definition on this client.
This option requires a file.