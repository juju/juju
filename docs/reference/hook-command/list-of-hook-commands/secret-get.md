(hook-command-secret-get)=
# `secret-get`
## Summary
Gets the content of a secret.

## Usage
```text
secret-get [options] [<ID> [key[#base64]]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `--label` |  | Specifies a label used to identify the secret in hooks. |
| `-o`, `--output` |  | Specify an output file |
| `--peek` | false | Gets the latest revision without requesting a tracking update. |
| `--refresh` | false | Gets the latest revision and also gets this same revision for subsequent calls. |

## Examples

    secret-get secret:9m4e2mr0ui3e8a215n4g
    secret-get secret:9m4e2mr0ui3e8a215n4g token
    secret-get secret:9m4e2mr0ui3e8a215n4g token#base64
    secret-get secret:9m4e2mr0ui3e8a215n4g --format json
    secret-get secret:9m4e2mr0ui3e8a215n4g --peek
    secret-get secret:9m4e2mr0ui3e8a215n4g --refresh
    secret-get secret:9m4e2mr0ui3e8a215n4g --label db-password


## Details

Read a secret by URI or by an existing label. To print one key's value, supply
the key after the ID; append `#base64` to print the encoded value.

Choose `--peek` or `--refresh` to read the latest revision. These options
cannot be combined.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/