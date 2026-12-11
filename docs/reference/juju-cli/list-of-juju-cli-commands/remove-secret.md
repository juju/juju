(command-juju-remove-secret)=
# `juju remove-secret`
## Summary
Remove a existing secret.

## Usage
```text
juju remove-secret [options] <ID>|<name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--revision` | 0 | remove the specified revision |

## Examples

    juju remove-secret my-secret
    juju remove-secret secret:9m4e2mr0ui3e8a215n4g
    juju remove-secret secret:9m4e2mr0ui3e8a215n4g --revision 4


## Details

To remove one revision, pass a positive revision number with `--revision`.
To remove the entire secret, leave out `--revision`.

Warning: Do not pass zero or a negative number. Juju treats either as if you
left out `--revision` and requests removal of the entire secret.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/