(command-juju-update-secret)=
# `juju update-secret`
## Summary
Update an existing secret.

## Usage
```text
juju update-secret [options] <ID>|<name> [key[#base64|#file]=value...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--auto-prune` | nil | Used to allow Juju to automatically remove revisions which are no longer being tracked by any observers |
| `--file` |  | A YAML file containing secret key values |
| `--info` |  | The secret description |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--name` |  | The new secret name |

## Examples

    juju update-secret secret:9m4e2mr0ui3e8a215n4g token=34ae35facd4
    juju update-secret secret:9m4e2mr0ui3e8a215n4g key#base64=AA==
    juju update-secret secret:9m4e2mr0ui3e8a215n4g --auto-prune
    juju update-secret secret:9m4e2mr0ui3e8a215n4g --name db-password \
        --info "my database password" \
        data#base64=ZGVtbw==
    juju update-secret db-pass --name db-password \
        --info "my database password"
    juju update-secret secret:9m4e2mr0ui3e8a215n4g --name db-password \
        --info "my database password" \
        --file=/path/to/file


## Details

Update a secret's content or metadata. When supplying content, include every key
that should be present in the new revision.

Use the `#base64` suffix on a key whose value is already base64 encoded.
Use the `#file` suffix to read a key's value from a file.

Automatic pruning is off for new secrets. Use `--auto-prune` to enable it
or `--auto-prune=false` to disable it. Leaving out the flag keeps the
current setting.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/