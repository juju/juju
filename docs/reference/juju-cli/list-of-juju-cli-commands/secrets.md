(command-juju-secrets)=
# `juju secrets`
> See also: [add-secret](#command-juju-add-secret), [remove-secret](#command-juju-remove-secret), [show-secret](#command-juju-show-secret), [update-secret](#command-juju-update-secret)

**Aliases:** list-secrets

## Summary
Lists secrets available in the model.

## Usage
```text
juju secrets [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--owner` |  | Filter by owner tag, such as unit-mysql-0 or application-mysql |
| `--revisions` | false | Show the secret revisions metadata |

## Examples

List secrets owned by mysql/0:

    juju secrets --owner unit-mysql-0

List revision metadata:

    juju secrets --revisions --format yaml


## Details

List secret metadata in the model. `--owner` takes an application or unit tag,
not a slash-separated unit name. For a unit owner, structured output shows the
unit name rather than the tag. The filter selects ownership, not grants.

To see revision metadata with `--revisions`, use JSON or YAML output.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/