(command-juju-logout)=
# `juju logout`
> See also: [change-user-password](#command-juju-change-user-password), [login](#command-juju-login)

## Summary
Logs a Juju user out of a controller.

## Usage
```text
juju logout [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--force` | false | Force logout when a locally recorded password is detected |

## Examples

    juju logout


## Details

If another client has logged in as the same user, they remain logged in.
This command only affects the local client.

The command fails with `preventing account loss` if the local client store
still holds a password for the account (for example after `juju bootstrap`
before running `juju change-user-password`, or after logging in to a public
controller by host name with a local password). This check can be
overridden with `--force` when you can sign in again.

By default, the controller is the current controller.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/