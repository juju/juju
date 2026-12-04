(command-juju-cancel-task)=
# `juju cancel-task`
> See also: [show-task](#command-juju-show-task)

## Summary
Request cancellation by exact task ID (cancellation unavailable).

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

## Details

In this release the command accepts exact task IDs (including full legacy
UUIDs) but cannot change an existing task's state. The CLI can exit
successfully without a result object when every cancellation fails. Use
juju show-task with the task ID to check its current state.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/