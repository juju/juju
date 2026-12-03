(command-juju-remove-cloud)=
# `juju remove-cloud`
> See also: [add-cloud](#command-juju-add-cloud), [update-cloud](#command-juju-update-cloud), [clouds](#command-juju-clouds)

## Summary
Removes a cloud from Juju.

## Usage
```text
juju remove-cloud [options] <cloud name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--target-controller` |  | The name of a JAAS managed controller to remove a cloud from |

## Examples

    juju remove-cloud mycloud
    juju remove-cloud mycloud --client
    juju remove-cloud mycloud --controller mycontroller


## Details

Use `--controller <controller>` to remove a definition from a
named controller or `--client` to remove a personal definition
from this client. Removing a client definition leaves any public or
built-in definition of the same name available.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/