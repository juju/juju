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

Show the results returned by a task with the given ID.
To poll while the task is pending or running, use
the `--wait` option with a positive duration, as in `--wait 5s` or `--wait 1h`.
Use `--watch`, `--wait 0` or `--wait 0s` to wait indefinitely.

The default behavior without `--wait` or `--watch` is to immediately check and return;
if the results are `pending`, then only the available information will be
displayed.  This is also the behavior when any negative time is given.

Pass the exact task ID, using the full UUID for a legacy task.