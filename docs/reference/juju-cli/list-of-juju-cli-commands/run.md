(command-juju-run)=
# `juju run`
> See also: [operations](#command-juju-operations), [show-operation](#command-juju-show-operation), [show-task](#command-juju-show-task)

## Summary
Run an action on a specified unit.

## Usage
```text
juju run [options] <unit> [<unit> ...] <action-name> [<key>=<value> [<key>[.<key> ...]=<value>]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--background` | false | Run the task in the background |
| `--color` | false | Use ANSI color codes in output |
| `--format` | plain | Specify output format (json&#x7c;plain&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-color` | false | Disable ANSI color codes in output |
| `-o`, `--output` |  | Specify an output file |
| `--params` |  | Path to yaml-formatted params file |
| `--string-args` | false | Use raw string values of CLI args |
| `--utc` | false | Show times in UTC |
| `--wait` | 0s | Maximum wait time for a task to complete |

## Examples

    juju run mysql/3 backup --background
    juju run mysql/3 backup --wait=2m
    juju run mysql/3 backup --format yaml
    juju run mysql/3 backup --utc
    juju run mysql/3 backup
    juju run mysql/leader backup
    juju show-operation <ID>
    juju run mysql/3 backup --params parameters.yml
    juju run sleeper/0 pause time=1000
    juju run sleeper/0 pause --string-args time=1000


## Details

Queue a named action on one or more units of the same application. Use a
unit name such as mysql/3, or mysql/leader to select the leader at queue
time, not when the task runs. Check for per-target failures. Use the
operation ID with juju show-operation and task IDs with juju show-task.

Use --background to return after enqueue without polling. In the
foreground, omitting --wait or passing --wait=0 gives a 60-second polling
deadline shared by all tasks after enqueue; a negative duration disables
that deadline. Polling expiry leaves no final formatted results.
The CLI does not cancel the tasks. Do not combine --background with a positive
--wait.

If just one task was queued, the CLI streams progress while it waits.
For a single result entry, plain output can print both stdout and stderr
to the same output stream. With multiple entries it omits both. Use
--format yaml or --format json for structured output.

Check per-target errors and task IDs: the command can exit successfully
even if no tasks were queued. After collecting results, it fails if a
task reports a positive return code. Check each task's status too: a
failed or error task without a positive return code need not fail the CLI.

Use juju actions &lt;application&gt; --schema to identify the inputs. Pass
--params &lt;file&gt; for a YAML parameter map, add key=value arguments, or do
both. Dots separate nested keys. Each segment starts and ends with a
lowercase ASCII letter or digit and may contain hyphens. Command-line
values override the corresponding file values; a dotted path replaces any
non-map intermediate value.
The CLI parses argument values as YAML unless --string-args is set; that
flag does not change how the file is read. An object or array value can be
queued, but it does not keep its type. If the schema requires that type,
the task fails validation before running the action.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/action/