(command-juju-show-operation)=
# `juju show-operation`
> See also: [run](#command-juju-run), [operations](#command-juju-operations), [show-task](#command-juju-show-task)

## Summary
Show an operation's state and tasks by ID.

## Usage
```text
juju show-operation [options] <operation-id>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--utc` | false | Show times in UTC |
| `--wait` | -1s | Wait for results |
| `--watch` | false | Wait indefinitely for results |

## Examples

    juju show-operation 1
    juju show-operation 1 --wait=2m
    juju show-operation 1 --watch


## Details

Use the exact operation ID to show the operation's status and its tasks.
To read stored task output, pass a task ID from the operation to juju show-task.

Omit --wait or use a negative duration to check once. To poll while the
operation is pending or running, give a positive duration such as `--wait 5s`
or `--wait 1h`. If it expires, the command returns an error without a
formatted result. Use --watch or --wait=0 to poll without a deadline. Polling
stops when the operation is no longer pending or running, including if
it becomes aborting. With --watch, omit --wait or leave it at -1s.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/