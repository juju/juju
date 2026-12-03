(command-juju-revoke)=
# `juju revoke`
> See also: [grant](#command-juju-grant)

## Summary
Revokes access from a Juju user for a model, controller, or application offer.

## Usage
```text
juju revoke [options] <user name> <permission> [<model name> ... | <offer url> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |

## Examples

Revoke `read` (and any higher) access from user `joe` for model `mymodel`:

    juju revoke joe read mymodel

Revoke `write` access from user `sam` for models `model1` and `model2`:

    juju revoke sam write model1 model2

Revoke `read` (and any higher) access from user `joe` for application offer `fred/prod.hosted-mysql`:

    juju revoke joe read fred/prod.hosted-mysql

Revoke `consume` access from user `sam` for application offers `fred/prod.hosted-mysql` and `mary/test.hosted-mysql`:

    juju revoke sam consume fred/prod.hosted-mysql mary/test.hosted-mysql


## Details

By default, the controller is the current controller.

With no target, revoke access on the controller; otherwise specify model
names or offer URLs, not both.

Revoking a permission sets the user's direct grant to the level immediately
below the named permission, or removes the direct grant when revoking the
lowest level (`read` or `login`). On a model or offer, revoking `admin` sets
an existing direct grant to `write` or `consume` even if the user currently
holds `read`, so check the user's direct grant first (`juju users <model>`
for a model, `juju offers <offer-name> --format yaml` for an offer, or
`juju users` for the controller) and specify a level they hold or lower.
When multiple models or offers are given, each target is updated
independently; a failure on one target does not roll back changes on the
others.

Valid access levels for models are:
    read
    write
    admin

Valid access levels for controllers are:
    login
    superuser

Valid access levels for application offers are:
    read
    consume
    admin

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/