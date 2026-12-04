(command-juju-exec)=
# `juju exec`
> See also: [run](#command-juju-run), [ssh](#command-juju-ssh)

## Summary
Run the commands on the remote targets specified.

## Usage
```text
juju exec [options] <commands>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-a`, `--app`, `--application` |  | One or more application names |
| `--all` | false | Run the commands on all the machines |
| `--background` | false | Run the task in the background |
| `--color` | false | Use ANSI color codes in output |
| `--execution-group` |  | Accepted but has no effect |
| `--format` | plain | Specify output format (json&#x7c;plain&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--machine` |  | One or more machine ids |
| `--no-color` | false | Disable ANSI color codes in output |
| `-o`, `--output` |  | Specify an output file |
| `--parallel` | true | Accepted but has no effect |
| `-u`, `--unit` |  | One or more unit ids |
| `--utc` | false | Show times in UTC |
| `--wait` | 0s | Maximum wait time for a task to complete |

## Examples


    juju exec --all -- hostname -f

    juju exec --unit hello/0 env


## Details

Run a shell command on the specified targets. Use --machine for machine IDs,
--application (or --app or -a) for application names, or --unit (or -u) for
unit names such as mysql/0 and mysql/leader. Separate multiple values for
one target type with commas. Repeating a flag for that type replaces its
previous values.
You must specify at least one target or use --all.

On a machine model, --all targets all machines, and cannot be combined
with other targets. On a Kubernetes model, specify applications or units.
To pass options to the shell command, put -- before the command.

If mysql has exactly two units, mysql/0 and mysql/1, --application mysql
is equivalent to --unit mysql/0,mysql/1.

The CLI accepts --parallel and --execution-group, but does not send them
to the controller. Neither flag changes scheduling.

In the foreground, the default wait is five minutes (also used for
--wait=0). The CLI sends the wait value as the shell execution timeout
and starts a separate polling deadline shared by all tasks after enqueue.
A negative wait disables CLI polling expiry but makes the agent execution
timeout due immediately. If polling expires, no final results are formatted
and the CLI does not cancel the tasks. Use --background to skip polling and
see IDs for any tasks that were queued. Do not combine it with a positive
--wait.

Check per-target errors and IDs: the command can exit successfully even if
no tasks were queued. It streams progress if exactly one task was queued.
After collecting results it fails if a task reports a positive return code;
check the task status too, since the status alone may not cause failure.

Plain output prints available stdout followed by stderr. It labels the
targets when more than one target contributed stream output.
To find the operation later, use juju operations; for a machine target,
use juju operations --machines &lt;id&gt; without an action-name filter.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/