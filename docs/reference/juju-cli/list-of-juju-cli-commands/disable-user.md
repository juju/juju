(command-juju-disable-user)=
# `juju disable-user`
> See also: [users](#command-juju-users), [enable-user](#command-juju-enable-user), [login](#command-juju-login)

## Summary
Disables a Juju user.

## Usage
```text
juju disable-user [options] <user name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |

## Examples

    juju disable-user bob


## Details
Disabling a user prevents new logins to the selected controller, including
with an unexpired 24-hour login token, without closing connections the user
already has open. This command has no effect on models that the disabled
user may have created or shared, applications associated with that user, or
the user's stored access grants.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/