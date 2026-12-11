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
| `--execution-group` |  | Request a shared lock for an execution group (not currently honoured by this client) |
| `--format` | plain | Specify output format (json&#x7c;plain&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--machine` |  | One or more machine ids |
| `--no-color` | false | Disable ANSI color codes in output |
| `-o`, `--output` |  | Specify an output file |
| `--parallel` | true | Request parallel execution (not currently honoured by this client) |
| `-u`, `--unit` |  | One or more unit ids |
| `--utc` | false | Show times in UTC |
| `--wait` | 0s | Maximum wait time for a task to complete |

## Examples

    juju exec --unit hello/0 env


## Details

Run a shell command on the specified targets.

Targets are specified using either machine ids, application names or unit
names.  At least one target specifier is needed.

Multiple values can be set for `--machine`, `--application`, and `--unit` by using
comma separated values.

These options also have shorter names:

- `--application` can also be specified as `--app` and `-a`
- `--unit` can also be specified as `-u`

Valid unit identifiers are:

  - a standard unit ID, such as `mysql/0` or;
  - leader syntax of the form `<application>/leader`, such as `mysql/leader`.

If the target is an application, the command is run on all units for that
application. For example, if there was an application `mysql` and that application
had two units, `mysql/0` and `mysql/1`, then `--application mysql`
is equivalent to `--unit mysql/0,mysql/1`.

On a machine model, `--all` targets all machines.
If you specify `--all` you cannot provide additional targets.

Since `juju exec` creates tasks, you can query for the status of commands
started on machines by calling `juju operations --machines <id>,...`.

If you need to pass options to the command being run, you must precede the
command and its arguments with `--`, to tell `juju exec` to stop processing
those arguments. For example:

    juju exec --all -- hostname -f

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/