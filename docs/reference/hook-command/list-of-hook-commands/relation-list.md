(hook-command-relation-list)=
# `relation-list`
## Summary
Lists relation units.

## Usage
```text
relation-list [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--app` | false | Lists remote application instead of participating units. |
| `--format` | smart | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `-r`, `--relation` |  | Specifies a relation by ID. |

## Details

List the counterpart units visible to this unit on the selected relation.
Use `--app` to print the counterpart application name.

In a relation hook the relation defaults from context. Elsewhere, supply
`-r` with the ID of a relation known to the unit.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/