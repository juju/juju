(command-juju-operations)=
# `juju operations`
> See also: [run](#command-juju-run), [show-operation](#command-juju-show-operation), [show-task](#command-juju-show-task)

**Aliases:** list-operations

## Summary
List operations for charm actions and shell commands.

## Usage
```text
juju operations [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--actions` |  | Comma separated list of charm action names to filter on |
| `--apps`, `--applications` |  | Comma separated list of applications to filter on |
| `--format` | plain | Specify output format (json&#x7c;plain&#x7c;yaml) |
| `--limit` | 0 | The maximum number of operations to return |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--machines` |  | Comma separated list of machines to filter on |
| `-o`, `--output` |  | Specify an output file |
| `--offset` | 0 | Return operations from offset onwards |
| `--status` |  | Comma separated list of task status values to filter on |
| `--units` |  | Comma separated list of units to filter on |
| `--utc` | false | Show times in UTC |

## Examples

    juju operations
    juju operations --format yaml
    juju operations --actions backup,restore
    juju operations --apps mysql,mediawiki
    juju operations --units mysql/0,mediawiki/1
    juju operations --machines 0,1
    juju operations --status pending,completed
    juju operations --apps mysql --units mediawiki/0 --status running --actions backup



## Details

List operations for charm actions and shell commands. Use --applications
(or --apps), --units or --machines to filter by receiver. An application
filter matches through that application's units. Use --actions for charm
action names; juju-exec is not a match for shell commands.

The --status flag takes task states: pending, running, completed, failed,
cancelled, aborting, aborted or error. The operation shown in the results
can have a different status.

Use --limit and --offset to page through results. Omit --limit for the
default of 50 or use a value from 1 to 50. A larger value can cause the
next-page command shown in plain output to skip results.
YAML and JSON results are keyed by operation ID and contain no paging
cursor. If nothing matches, the CLI reports it without a result object.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/