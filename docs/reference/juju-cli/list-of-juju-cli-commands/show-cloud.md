(command-juju-show-cloud)=
# `juju show-cloud`
> See also: [clouds](#command-juju-clouds), [add-cloud](#command-juju-add-cloud), [update-cloud](#command-juju-update-cloud)

## Summary
Shows detailed information for a cloud.

## Usage
```text
juju show-cloud [options] <cloud name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--format` | display | Specify output format (display&#x7c;json&#x7c;yaml) |
| `--include-config` | false | Print available config option details specific to the specified cloud |
| `-o`, `--output` |  | Specify an output file |

## Examples

    juju show-cloud google
    juju show-cloud azure-china --output ~/azure_cloud_details.txt
    juju show-cloud myopenstack --controller mycontroller
    juju show-cloud myopenstack --client
    juju show-cloud myopenstack --client --controller mycontroller


## Details

The output includes the cloud type, authentication types, regions and endpoints.
For a client definition, the `defined` field shows its source.
Use `--include-config` to add available option names, types and
descriptions from the provider schema, not stored configuration values.

Use `--controller <controller>` for a controller definition or
`--client` for the client definition. With neither flag, the command
queries the client and the current controller, if one is selected.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/