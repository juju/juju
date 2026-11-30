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
| `--config` |  | YAML configuration file, or - for stdin |
| `--import-id` |  | Register with this ID; an existing ID updates that registration instead of creating a new one |

## Examples

Register a Vault backend named `myvault` using the settings in a private YAML file:

    juju add-secret-backend myvault vault --config vault_config.yaml

Register a Vault backend named `myvault` using the settings in a private YAML file and request a two-hour lifetime for Juju's Vault access token:

    juju add-secret-backend myvault vault --config vault_config.yaml token-rotate=2h


## Details

Registers a store on the controller; it does not select a backend for a model.
Supply configuration as key=value arguments, a YAML mapping with `--config`, or
both. Use `--config -` to read stdin. Arguments override keys from the file.
For a provider that supports token refresh, token-rotate takes a duration
of at least one hour. Omit it to register without requesting refresh.

Keep token, password and key credentials out of the shell history and off
disk where practical: restrict a credential file to its owner (`chmod 600`)
and delete it once registration succeeds, or pass it with `--config -` on
stdin; a `token=` or `password=` key=value argument lands in the shell's
command history and is visible in the process list while the command runs.

The command prints no ID on success. Omit `--import-id` for a new registration;
supplying an existing ID can update that registration instead.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/