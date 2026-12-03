(command-juju-regions)=
# `juju regions`
> See also: [add-cloud](#command-juju-add-cloud), [clouds](#command-juju-clouds), [show-cloud](#command-juju-show-cloud), [update-cloud](#command-juju-update-cloud), [update-public-clouds](#command-juju-update-public-clouds)

**Aliases:** list-regions

## Summary
Lists regions for a given cloud.

## Usage
```text
juju regions [options] <cloud>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Examples

    juju regions aws
    juju regions aws --controller mycontroller
    juju regions aws --client
    juju regions aws --client --controller mycontroller


## Details

List regions for a given cloud.

Use `--controller <controller>` to read the named controller's
definition or `--client` to read the client definition. With
neither flag, the command queries the client and the current controller,
if one is selected.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/