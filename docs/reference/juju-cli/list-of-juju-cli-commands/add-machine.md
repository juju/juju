(command-juju-add-machine)=
# `juju add-machine`
> See also: [remove-machine](#command-juju-remove-machine), [model-constraints](#command-juju-model-constraints), [set-model-constraints](#command-juju-set-model-constraints)

## Summary
Provision a new machine or assign one to the model.

## Usage
```text
juju add-machine [options] [lxd[:<machine-id>] | ssh:[<user>@]<host>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--base` |  | Specify the operating system base to install on the new machine(s) |
| `--constraints` | [] | Specify machine constraints that override corresponding model constraints |
| `--disks` |  | Accepted for compatibility; it has no effect |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-n` | 1 | Specify the number of machines to add |
| `--private-key` |  | Specify the path to the private key to use during the connection |
| `--public-key` |  | Specify the path to the public key to add to the remote authorized keys |

## Examples

Start a new machine by requesting one from the cloud provider:

	juju add-machine

Start 2 new machines:

	juju add-machine -n 2

Start a LXD container on a new machine instance and add both as machines:

	juju add-machine lxd

Start two machine instances, each hosting a LXD container, then add all four as machines:

	juju add-machine lxd -n 2

Create a container on machine 4 and add it as a machine:

	juju add-machine lxd:4

Start a new machine and require that it has 8GB RAM:

	juju add-machine --constraints mem=8G

Start a new machine within the "us-east-1a" availability zone:

	juju add-machine --constraints zones=us-east-1a

Allocate a machine to the model via SSH:

	juju add-machine ssh:user@10.10.0.3

Allocate a machine specifying the private key to use during the connection:

	juju add-machine ssh:user@10.10.0.3 --private-key /tmp/id_ed25519

Allocate a machine specifying a public key to set in the list of authorized keys in the machine:

	juju add-machine ssh:user@10.10.0.3 --public-key /tmp/id_ed25519.pub

Allocate a machine specifying a public key to set in the list of authorized keys and the private key to used during the connection:

	juju add-machine ssh:user@10.10.0.3 --public-key /tmp/id_ed25519.pub --private-key /tmp/id_ed25519


## Details

Add a machine to a machine model. You can request a new cloud instance,
create an LXD container, or register an existing host over SSH.

To request a new cloud instance, omit the argument.
Use `--base` to choose the base and `--constraints` to specify machine
constraints. Use `-n` to request more than one machine.

Use `lxd` to request a new machine with an LXD container on it, or
`lxd:<machine-id>` to add a container on an existing top-level machine.
You cannot use `-n` to request multiple containers on a named host.

Use `ssh:[<user>@]<host>` to add an existing computer reachable from the
client over SSH. Pass key paths with `--private-key` and `--public-key`.

The command reports the machine or container ID; check `juju machines`
for provisioning progress. The unmanaged cloud provider cannot provision
a new instance.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/