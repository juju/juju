(command-juju-revoke-cloud)=
# `juju revoke-cloud`
> See also: [grant-cloud](#command-juju-grant-cloud)

## Summary
Revokes access from a Juju user for a cloud.

## Usage
```text
juju revoke-cloud [options] <user name> <permission> <cloud name> ...
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |

## Examples

Revoke `add-model` (and 'admin') access from user `joe` for cloud `fluffy`:

    juju revoke-cloud joe add-model fluffy

Revoke `admin` access from user `sam` for clouds `fluffy` and `rainy`:

    juju revoke-cloud sam admin fluffy rainy



## Details
Revoking `admin` access, from a user who has that permission, leaves that
user with a direct `add-model` grant. Revoking `add-model` access also
revokes `admin` access, removing the user's direct grant. When multiple
clouds are given, each cloud is updated independently; a failure on one
cloud does not roll back changes on the others.

Valid access levels are:
    admin
    add-model

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/