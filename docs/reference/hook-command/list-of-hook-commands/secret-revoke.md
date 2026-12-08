(hook-command-secret-revoke)=
# `secret-revoke`
## Summary
Revokes access to a secret.

## Usage
```text
secret-revoke [options] <ID>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--app`, `--application` |  | Specifies the application for which to revoke access. |
| `-r`, `--relation` |  | Identifies the application by its relation. |
| `--unit` |  | Specifies the unit for which to revoke access. |

## Examples

    secret-revoke secret:9m4e2mr0ui3e8a215n4g
    secret-revoke secret:9m4e2mr0ui3e8a215n4g --relation 1
    secret-revoke secret:9m4e2mr0ui3e8a215n4g --app mediawiki
    secret-revoke secret:9m4e2mr0ui3e8a215n4g --unit mediawiki/6


## Details

Revoke a secret grant from a related application or unit. To identify the
application, use the current relation hook or pass `--relation`. A relation
identifies the application; it does not limit revocation to that relation.
Outside a relation hook, use `--app` or `--unit` to name the target directly.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/