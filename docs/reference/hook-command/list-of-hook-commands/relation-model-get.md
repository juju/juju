(hook-command-relation-model-get)=
# `relation-model-get`
## Summary
Gets details about the model housing a related application.

## Usage
```text
relation-model-get [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | smart | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `-r`, `--relation` |  | Specifies a relation by ID. |

## Details

Report the UUID of the model hosting the counterpart application. It is the
local model UUID for a same-model relation and the offering model UUID when
read from the consuming side of a cross-model relation.

In a relation hook the relation defaults from context. Elsewhere, supply
`-r` with the ID of a relation known to the unit.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/