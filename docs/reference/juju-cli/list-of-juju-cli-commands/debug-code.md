(command-juju-debug-code)=
# `juju debug-code`
> See also: [ssh](#command-juju-ssh), [debug-hooks](#command-juju-debug-hooks)

## Summary
Launch a tmux session to debug hooks and/or actions.

## Usage
```text
juju debug-code [options] <unit name> [hook or action names]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--at` | all | Specify the value that the `JUJU_DEBUG_AT` environment variable will be set to. This variable tells the charm where you want to stop. |
| `--container` |  | the container name of the target pod |
| `--direct` | false | Use the legacy Juju 3 machine SSH or Kubernetes API route instead of the SSH jump server |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-host-key-checks` | false | Skip host key checking (INSECURE) |
| `--print-keys` | false | Print SHA256 fingerprints of the controller and virtual host keys |
| `--proxy` | &lt;auto&gt; | Proxy through the controller machine's OpenSSH server (requires `--direct`; defaults to the model's `proxy-ssh` setting) |
| `--pty` | &lt;auto&gt; | Enable pseudo-tty allocation |
| `--show-command` | false | Print the OpenSSH command for the jump route instead of running it |
| `--ssh-key` |  | Private key to offer to the controller's SSH jump server |

## Examples

Debug all hooks and actions of unit `mysql/0`:

    juju debug-code mysql/0

Debug all hooks and actions of the current `mysql` leader:

    juju debug-code mysql/leader

Debug the `config-changed` hook of unit `mysql/1`:

    juju debug-code mysql/1 config-changed

Debug the `pull-site` action and the `update-status` hook of unit `hello-kubecon/0`:

    juju debug-code hello-kubecon/0 pull-site update-status

Debug the `leader-elected` hook of unit `mysql/0` with `JUJU_DEBUG_AT` set to `hook`:

    juju debug-code --at=hook mysql/0 leader-elected


## Details

The command launches a `tmux` session that will intercept matching hooks and/or
actions.

Initially, the `tmux` session will take you to `/var/lib/juju` or `/home/ubuntu`.
As soon as a matching hook or action is fired, the hook or action is executed
and the `JUJU_DEBUG_AT` variable is set. Charms implementing support for this
should set debug breakpoints based on the environment variable. Charms written
with the Ops library automatically provide support for this.

Valid unit identifiers are:
- a standard unit ID, such as `mysql/0` or;
- leader syntax of the form `<application>/leader`, such as `mysql/leader`.

If no hook or action is specified, all hooks and actions will be intercepted.

See `juju help ssh` for information about SSH related options
accepted by the `debug-code` command.