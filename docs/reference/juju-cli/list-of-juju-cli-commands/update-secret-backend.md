(command-juju-update-secret-backend)=
# `juju update-secret-backend`
> See also: [add-secret-backend](#command-juju-add-secret-backend), [secret-backends](#command-juju-secret-backends), [remove-secret-backend](#command-juju-remove-secret-backend), [show-secret-backend](#command-juju-show-secret-backend)

## Summary
Update an existing secret backend on the controller.

## Usage
```text
juju update-secret-backend [options] <backend-name> (--config <file> | <key>=<value> | --reset <key>) ...
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-c`, `--controller` |  | Controller to operate in |
| `--config` |  | Path to yaml-formatted configuration file, or - for stdin |
| `--force` | false | Force update even if the backend is unreachable |
| `--reset` |  | Reset the provided config key; repeat for each key |

## Examples

Update the `myvault` backend from a configuration file:

    juju update-secret-backend myvault --config /path/to/cfg.yaml

Rename the `myvault` backend to `myvault2`:

    juju update-secret-backend myvault name=myvault2

Update the `myvault` backend from a configuration file and set a one-hour token rotation interval:

    juju update-secret-backend myvault token-rotate=1h --config /path/to/cfg.yaml

Disable automatic token rotation on `myvault`:

    juju update-secret-backend myvault token-rotate=0

Reset the `ca-cert` and `tls-server-name` config keys on `myvault`:

    juju update-secret-backend myvault --reset ca-cert --reset tls-server-name


## Details

Updates an existing secret backend for storing secret content.

You must specify the current name of the backend to update, followed by a
config file, `key=value` arguments, or `--reset` flags. Pass `name=<new-name>`
to rename the backend. Config may be specified as `key=value` arguments or
read from a file with `--config` (use `--config -` for stdin). Any `key=value`
arguments override file content if both are specified. A `token=` or
`password=` argument is recorded in shell history and visible in the process
list while the command runs; pass credentials with `--config` instead.

Config attributes may be reset to their default values using `--reset`,
applied after file and `key=value` updates. Repeat `--reset` once per key;
commas do not separate keys.

To rotate the backend access credential/token (if supported by the provider),
use `token-rotate` and supply a duration of at least `1h`. To disable an
existing token rotation interval, supply `token-rotate=0` (`--reset token-rotate`
has no effect).

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/