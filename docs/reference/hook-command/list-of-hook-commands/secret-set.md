(hook-command-secret-set)=
# `secret-set`
## Summary
Updates an existing secret.

## Usage
```text
secret-set [options] <ID> [key[#base64|#file]=value...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--description` |  | Specifies the secret description. |
| `--expire` |  | Specifies either a duration or time when the secret should expire. |
| `--file` |  | Specifies a YAML file containing secret key values. |
| `--label` |  | Specifies a label used to identify the secret in hooks. |
| `--owner` | application | Chooses the owner for secret-add (application or unit); ignored by secret-set. |
| `--rotate` |  | Specifies the secret rotation policy. |

## Examples

    secret-set secret:9m4e2mr0ui3e8a215n4g token=34ae35facd4
    secret-set secret:9m4e2mr0ui3e8a215n4g key#base64=AA==
    secret-set secret:9m4e2mr0ui3e8a215n4g --rotate monthly token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 24h
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 24h token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 2025-01-01T06:06:06 token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password" \
        data#base64=s3cret==
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password"
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password" \
        --file=/path/to/file
        # With YAML-like content, one key per line, value coerced to a string:
        # string42: 42
        # null-byte: "\0"
        # key#base64: AA==


## Details

Supply the full set of keys for a content update. Use the `#base64` suffix
on a key whose value is already base64 encoded. To update metadata alone, omit
the content. This command accepts `--owner` but does not use it.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/