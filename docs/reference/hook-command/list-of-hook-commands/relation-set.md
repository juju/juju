(hook-command-relation-set)=
# `relation-set`
## Summary
Sets relation settings.

## Usage
```text
relation-set [options] key=value [key=value ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--app` | false | Sets relation settings for the application instead of the unit (leader only). |
| `--file` |  | Specifies a file containing key-value pairs. |
| `--format` |  | (DEPRECATED) Format flag. |
| `-r`, `--relation` |  | Specifies a relation by ID. |

## Examples

    relation-set port=80 tuning=default

    relation-set -r server:3 maintenance-window=planned


## Details

Stage string settings for this unit on one relation. To stage settings for
the unit's application, the unit must be leader and use `--app`. An empty
value removes the key. Read an application value with `relation-get --app`.

`-r` selects the relation; it is required outside a relation hook. For
large sets of arguments, `--file` accepts a YAML map, or `-` for standard
input. Key=value arguments override entries from the file.

A successful hook or unit command submits the staged changes for commit.
Success from `relation-set` alone does not publish them.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/