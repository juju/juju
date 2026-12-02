(command-juju-enable-user)=
# `juju enable-user`
> See also: [users](#command-juju-users), [disable-user](#command-juju-disable-user), [login](#command-juju-login)

## Summary
Re-enables a previously disabled Juju user.

## Usage
```text
juju enable-user [options] <user name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |

## Examples

    juju enable-user bob


## Details
Re-enabling a disabled user restores login to the selected controller along
with any access grants preserved when the user was disabled (those grants
are hidden from user, model, cloud, and offer listings while the user is
disabled). A removed user cannot be re-enabled.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/