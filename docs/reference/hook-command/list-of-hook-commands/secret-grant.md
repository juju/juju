(hook-command-secret-grant)=
# `secret-grant`
## Summary
Grants access to a secret.

## Usage
```text
secret-grant [options] <ID>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-r`, `--relation` |  | Specifies the relation with which to associate the grant. |
| `--unit` |  | Specifies the unit to grant access. |

## Examples

    secret-grant secret:9m4e2mr0ui3e8a215n4g -r 0 --unit mediawiki/6
    secret-grant secret:9m4e2mr0ui3e8a215n4g --relation db:2


## Details

Grant read access to the application at the other end of a relation.
Specify `--relation` when outside a relation hook. Within the same model,
use `--unit` if the target is one unit of the related application.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/