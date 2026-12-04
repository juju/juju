(command-juju-show-task)=
# `juju show-task`
> See also: [cancel-task](#command-juju-cancel-task), [run](#command-juju-run), [operations](#command-juju-operations), [show-operation](#command-juju-show-operation)

## Summary
Show results of a task by ID.

## Usage
```text
juju show-task [options] <task ID>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | plain | Specify output format (json&#x7c;plain&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--utc` | false | Show times in UTC |
| `--wait` | -1s | Maximum wait time for a task to complete |
| `--watch` | false | Wait indefinitely for results |

## Examples

    juju show-task 1
    juju show-task 1 --wait=2m
    juju show-task 1 --watch


## Details

Use the exact task ID, not an operation ID or a prefix, to read its state
and available stored output. A legacy UUID must be supplied in full.

Omit --wait or use a negative duration to check once. If the task is still
pending or running, use a positive duration such as `--wait 5s` or
`--wait 1h` to poll and stream available progress.
If it expires, the command returns an error without a formatted result.
Use --watch or --wait=0 to poll without a deadline while the task is
pending or running. With --watch, omit --wait or leave it at -1s.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/