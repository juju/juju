(command-juju-cancel-task)=
# `juju cancel-task`
> See also: [show-task](#command-juju-show-task)

## Summary
Request cancellation by exact task ID.

## Usage
```text
juju cancel-task [options] <task-id> [<task-id> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |

## Examples

To request cancellation for one task:

    juju cancel-task 1

To request cancellation for multiple tasks:

    juju cancel-task 1 2 3


## Details

Pass one or more exact task IDs. Use full UUIDs, not prefixes, for legacy
tasks.

Use `juju show-task <task-id>` to check whether the task has stopped.
Submitting a cancellation request does not confirm that the task stopped.