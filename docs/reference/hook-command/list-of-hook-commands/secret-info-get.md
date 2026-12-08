(hook-command-secret-info-get)=
# `secret-info-get`
## Summary
Gets a secret's metadata info.

## Usage
```text
secret-info-get [options] [<ID>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `--label` |  | Specifies a label used to identify the secret. |
| `-o`, `--output` |  | Specify an output file |

## Examples

    secret-info-get secret:9m4e2mr0ui3e8a215n4g
    secret-info-get --label db-password


## Details

Get metadata for an owned secret. Specify either the secret ID or `--label`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/