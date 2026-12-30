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

Show the status and tasks of the operation with the given ID.
To read stored task output, use `juju show-task` with the task ID.
To poll while the operation is pending or running, use
the `--wait` option with a positive duration, as in `--wait 5s` or `--wait 1h`.
Use `--watch`, `--wait 0` or `--wait 0s` to wait indefinitely.

The default behavior without `--wait` or `--watch` is to immediately check and return;
if the results are `pending`, then only the available information will be
displayed.  This is also the behavior when any negative time is given.