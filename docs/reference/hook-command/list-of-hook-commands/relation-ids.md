(hook-command-relation-ids)=
# `relation-ids`
## Summary
Lists all relation IDs for the given endpoint.

## Usage
```text
relation-ids [options] <name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--format` | smart | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Examples

    relation-ids database


## Details

List the endpoint:number identifiers for non-dead relations of the named
local endpoint. In a relation hook, omitting the name selects the hook's
endpoint. Use an identifier with `relation-list`, `relation-get`,
`relation-set`, or `relation-model-get`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/