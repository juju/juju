(command-juju-add-secret-backend)=
# `juju add-secret-backend`
> See also: [secret-backends](#command-juju-secret-backends), [remove-secret-backend](#command-juju-remove-secret-backend), [show-secret-backend](#command-juju-show-secret-backend), [update-secret-backend](#command-juju-update-secret-backend)

## Summary
Add a new secret backend to the controller.

## Usage
```text
juju add-secret-backend [options] <backend-name> <backend-type> (--config <file> | <key>=<value> ...) [<key>=<value> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-c`, `--controller` |  | Controller to operate in |
| `--config` |  | Path to yaml-formatted configuration file, or - for stdin |
| `--import-id` |  | Add the backend with the specified ID; an existing ID updates that backend instead of adding a new one |

## Examples

Add a Vault secret backend named `myvault` from a configuration file:

    juju add-secret-backend myvault vault --config /path/to/cfg.yaml

Add a Vault secret backend named `myvault` with a one-hour token rotation interval:

    juju add-secret-backend myvault vault token-rotate=1h --config /path/to/cfg.yaml


## Details

Adds a new secret backend for storing secret content; it does not select the
backend for a model.

You must specify a name for the backend and its type, followed by any
necessary backend-specific config values. Config may be specified as
`key=value` arguments or read from a file with `--config` (use `--config -`
for stdin). Any `key=value` arguments override file content if both are
specified. A `token=` or `password=` argument is recorded in shell history and
visible in the process list while the command runs; pass credentials with
`--config` instead.

To rotate the backend access credential/token (if supported by the provider),
use `token-rotate` and supply a duration of at least `1h`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/