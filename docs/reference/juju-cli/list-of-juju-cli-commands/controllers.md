(command-juju-controllers)=
# `juju controllers`
> See also: [models](#command-juju-models), [show-controller](#command-juju-show-controller)

**Aliases:** list-controllers

## Summary
Lists controllers registered with this Juju client.

## Usage
```text
juju controllers [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `--managed` | false | Show controllers managed by JAAS |
| `-o`, `--output` |  | Specify an output file |
| `--refresh` | false | Connect to each controller to download the latest details |

## Examples

    juju controllers
    juju controllers --format json --output ~/tmp/controllers.json



## Details

In the default tabular output, the current controller is marked with an asterisk.
With `--refresh` the client tries to contact each controller. If refresh fails
for a controller, its entry can still show cached data.