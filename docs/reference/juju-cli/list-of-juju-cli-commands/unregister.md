(command-juju-unregister)=
# `juju unregister`
> See also: [destroy-controller](#command-juju-destroy-controller), [kill-controller](#command-juju-kill-controller), [register](#command-juju-register)

## Summary
Unregisters a Juju controller.

## Usage
```text
juju unregister [options] <controller name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--no-prompt` | false | Do not ask for confirmation |

## Examples

    juju unregister my-controller


## Details

Removes local connection information for the specified controller, including
any local entries with the same controller UUID. It does not contact the
controller.

This command does not destroy the controller.  In order to regain access to an
unregistered controller, it will need to be added again using the `juju register`
command.