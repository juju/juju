(command-juju-recover)=
# `juju recover`
> See also: [bootstrap](#command-juju-bootstrap), [create-backup](#command-juju-create-backup), [unregister](#command-juju-unregister)

## Summary
Recover a controller from a backup archive.

## Usage
```text
juju recover [options] <backup-file> <assertion-file>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |

## Details
Controller recovery uses a backup archive and its unsigned SHA-256 assertion
to restore a controller on a replacement machine or Kubernetes namespace.
The client must be able to resolve the cloud named in the archive. On a new
workstation, add the cloud with 'juju add-cloud --client', or a Kubernetes
cloud with 'juju add-k8s --client', if it is not already available.

Kubernetes recovery supports archives from controller/0. Scaling down an
HA controller can leave another ordinal as the sole controller. Recovery
rejects archives from that ordinal before creating a replacement namespace.

The replacement verifies the uploaded archive, replays the controller and
model databases, and updates the controller state, admin password and local
agent password. Object store restoration and client registration are pending.
The command leaves the replacement in place for inspection and exits with an
error that identifies the instance or Kubernetes namespace.

Recovery re-enables a disabled admin account and invalidates its pending
registration code. The archived admin must have controller login access.
If the controller model uses a cloud credential, recovery updates that
credential in place. Every model sharing it uses the replacement credential.

The recovering client's Juju SSH public keys are installed on the replacement
machine so it can be inspected over SSH while recovery is pending. They grant
access to the machine only, not to the controller API.