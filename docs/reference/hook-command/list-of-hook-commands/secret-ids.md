(hook-command-secret-ids)=
# `secret-ids`
## Summary
Prints secret IDs.

## Usage
```text
secret-ids [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | smart | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Examples

    secret-ids


## Details

Print the IDs of secrets owned by this unit. For the leader, include IDs of
secrets owned by the application.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/