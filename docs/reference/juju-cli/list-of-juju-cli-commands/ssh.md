(command-juju-ssh)=
# `juju ssh`
> See also: [scp](#command-juju-scp)

## Summary
Initiates an SSH session or executes a command on a Juju machine or container.

## Usage
```text
juju ssh [options] <[user@]target> [openssh options] [command]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--container` |  | the container name of the target pod |
| `--direct` | false | Use the legacy Juju 3 machine SSH or Kubernetes API route instead of the SSH jump server |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-host-key-checks` | false | Skip host key checking (INSECURE) |
| `--print-keys` | false | Print SHA256 fingerprints of the controller and virtual host keys |
| `--proxy` | &lt;auto&gt; | Proxy through the controller machine's OpenSSH server (requires --direct; defaults to the model's proxy-ssh setting) |
| `--pty` | &lt;auto&gt; | Enable pseudo-tty allocation |
| `--show-command` | false | Print the OpenSSH command instead of executing it |
| `--ssh-key` |  | Private key to offer to the controller's SSH jump server |

## Examples

Connect to machine 0:

    juju ssh 0

Connect to machine 1 and run command 'uname -a':

    juju ssh 1 uname -a

Connect to the leader mysql unit:

    juju ssh mysql/leader

Connect to a specific mysql unit:

    juju ssh mysql/0

Print the controller and virtual host key fingerprints for a mysql unit:

    juju ssh --print-keys mysql/0

Connect directly to a machine-backed unit as a different remote user:

    juju ssh --direct jenkins@jenkins/0

Select a private key for the jump server:

    juju ssh --ssh-key ~/.ssh/my_private_key mysql/0 echo hello

Allow the Juju snap to access FIDO/U2F security keys:

    sudo snap connect juju:u2f-devices

Select a FIDO/U2F security key (e.g. YubiKey) for the jump server:

    juju ssh --ssh-key ~/.ssh/id_ed25519_sk mysql/0

Connect to the default charm container of Kubernetes unit `snappass/0`:

	juju ssh snappass/0

Connect to Kubernetes unit `snappass/0` by explicitly selecting its charm container:

	juju ssh --container charm snappass/0

Connect to the `redis` workload container of Kubernetes unit `snappass/0`:

	juju ssh --container redis snappass/0

Show the active Pebble plan for the `redis` container from the charm container of `snappass/0`:

    juju ssh snappass/0 PEBBLE_SOCKET=/charm/containers/redis/pebble.socket /charm/bin/pebble plan

Connect directly to the default `api-server` container of pod 0 in the Kubernetes controller model:

    juju ssh --direct 0

Connect directly to the charm container of pod 0 in the Kubernetes controller model:

    juju ssh --direct --container charm 0


## Details

Open an interactive shell or run a command on a machine or container in a
model. Choose a target from `juju status`: a top-level machine number
(e.g. `0`) or a unit name (e.g. `mysql/0` or `mysql/leader`). In a
Kubernetes model, use a unit name, not a machine number. By default, the
session connects through the controller's SSH jump server.

For a machine or machine-backed unit, a command runs as `ubuntu`; omit the
command to open a shell. A `user@` prefix does not change this backend login.
For a Kubernetes unit, the command runs in the `charm` container by default.
Use `--container` to choose another container in the same pod. With no
command the client requests a Bash login shell. If Bash is not installed,
specify a shell the image provides, for example `juju ssh mysql/0 sh`.

When `juju ssh` is executed without a terminal attached, e.g., when piping the
output of another command into it, then the default behavior is to not allocate
a pseudo-terminal (pty) for the ssh session; otherwise a pty is allocated. This
behavior can be overridden by explicitly specifying the behavior with
`--pty=true` or `--pty=false`.

Without `--ssh-key`, the jump route offers Juju's own client keys plus
any of OpenSSH's standard identity files (such as `~/.ssh/id_ed25519`)
that exist. Select one private key instead with `--ssh-key`. To pass
options to the local OpenSSH client, put them between the target and the
remote command. An `-i` option there does not select the jump identity.

Direct mode is how Juju SSH connected before 4.1, without the jump
server. Specify `--direct` to use it. The client does not switch to
it automatically, so give the flag yourself when connecting to an older
controller without jump support, such as Juju 3.

On machine models, direct mode uses ordinary SSH, where
`user@target` selects a remote account. On Kubernetes, it uses the
Kubernetes API instead of the controller's SSH server. Targeting a
machine number in the controller model defaults the container to
`api-server` instead of `charm`, for example to reach that
model's `api-server` container.

On machine models, `--direct --proxy` connects through the controller
machine's OpenSSH server (port 22 by default). If you omit `--proxy` in
direct mode, Juju uses the model's `proxy-ssh` setting. To bypass the
proxy when your client can reach the machine directly, use `--direct --proxy=false`.

On the jump route, the client checks both server host keys against keys
obtained from the Juju API by default. Disabling checks with `--no-host-key-checks`
risks connecting to an impostor. Use `--show-command` to print an OpenSSH
invocation rather than run the jump session. When you run it, OpenSSH uses its own host-key
configuration, not the client's temporary known-hosts file.

Use `--print-keys` to display both expected SHA256 fingerprints from the
authenticated Juju API without opening a target session. Compare each
OpenSSH trust prompt with the fingerprint for that hop.
The `--print-keys` option cannot be combined with `--direct` or
`--show-command`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/ssh-server/