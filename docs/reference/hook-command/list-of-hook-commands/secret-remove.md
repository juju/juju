(hook-command-secret-remove)=
# `secret-remove`
## Summary
Removes an existing secret.

## Usage
```text
secret-remove [options] <ID>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--revision` | 0 | Removes the specified revision. |

## Examples

    secret-remove secret:9m4e2mr0ui3e8a215n4g


## Details

To remove one revision, pass a positive revision number with `--revision`.
To remove the entire secret, leave out `--revision`.

Warning: Do not pass zero or a negative number. Juju treats either as if you
left out `--revision` and requests removal of the entire secret.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/