(command-juju-show-secret)=
# `juju show-secret`
> See also: [add-secret](#command-juju-add-secret), [update-secret](#command-juju-update-secret), [remove-secret](#command-juju-remove-secret)

## Summary
Shows details for a specific secret.

## Usage
```text
juju show-secret [options] <ID>|<name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `-r`, `--revision` | 0 |  |
| `--reveal` | false | Reveal secret values, applicable to yaml or json formats only |
| `--revisions` | false | Show the secret revisions metadata |

## Examples

    juju show-secret my-secret
    juju show-secret 9m4e2mr0ui3e8a215n4g
    juju show-secret secret:9m4e2mr0ui3e8a215n4g --revision 2
    juju show-secret 9m4e2mr0ui3e8a215n4g --revision 2 --reveal
    juju show-secret 9m4e2mr0ui3e8a215n4g --revisions
    juju show-secret 9m4e2mr0ui3e8a215n4g --reveal


## Details

Displays the details of a specified secret.
Use the secret ID or URI for an exact match. A name or charm label can match
more than one owner's secret.

Use `--reveal` to request the latest content, or combine `--reveal`
with `--revision N` to request the content of revision N.
Use `--revisions` to list revision metadata without requesting content.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/