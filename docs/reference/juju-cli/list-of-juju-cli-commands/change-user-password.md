(command-juju-change-user-password)=
# `juju change-user-password`
> See also: [add-user](#command-juju-add-user), [register](#command-juju-register)

## Summary
Changes the password for the current or specified Juju user.

## Usage
```text
juju change-user-password [options] [username]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-c`, `--controller` |  | Controller to operate in |
| `--no-prompt` | false | Don't prompt for password; instead, read a line from stdin. |
| `--reset` | false | Reset another local user's password and issue a registration string. |

## Examples

    juju change-user-password
    juju change-user-password bob
    juju change-user-password bob --reset
    juju change-user-password -c another-known-controller
    juju change-user-password bob --controller another-known-controller


## Details

The user is, by default, the current local user. If no controller is
specified, the current controller is used. Setting a password invalidates
any registration string previously issued for that user.

A controller superuser can change the password for another local user by
providing the username as an argument, or pass `--reset` with another local
user's username to invalidate that user's current password and any prior
registration string and issue a new registration string for `juju register`.
With `--reset`, omitting the username or passing your own username prints
guidance and makes no change.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/