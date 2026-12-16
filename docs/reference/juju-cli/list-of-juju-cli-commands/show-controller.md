(command-juju-show-controller)=
# `juju show-controller`
> See also: [controllers](#command-juju-controllers)

## Summary
Shows detailed information of a controller.

## Usage
```text
juju show-controller [options] [<controller name> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `--show-password` | false | Show password for logged in user |

## Examples

    juju show-controller
    juju show-controller aws google


## Details
Shows details for one or more registered controllers and the accounts used to
connect to them. With no name, it uses the current controller. A working API
connection is required; the model inventory is shown only to controller
superusers.