(command-juju-recover)=
# `juju recover`
> See also: [bootstrap](#command-juju-bootstrap), [create-backup](#command-juju-create-backup), [unregister](#command-juju-unregister)

## Summary
Replay controller databases from a backup archive onto replacement infrastructure.

## Usage
```text
juju recover [options] <backup-file> <assertion-file>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |

## Examples

Replay the databases from a backup archive and its matching assertion:

    juju recover production.tar.gz production.assert


## Details
Recovery uses a backup archive and its unsigned SHA-256 assertion to replay
databases on a replacement machine or in a replacement Kubernetes namespace.
It does not produce a working controller. The command leaves the replacement
for inspection and exits with an error identifying it after replay.

The client must be able to resolve the cloud named in the archive and
authenticate to provision on that provider. If the cloud is not already
available locally, add it with `juju add-cloud --client` or `juju add-k8s --client`.

For machine recovery, the client must match the archive's major and minor
version and, for a prerelease, its tag and prerelease number. The client
needs a local Juju SSH private key to connect to the replacement. Juju
installs the matching public key for machine access, not controller API
access.

For Kubernetes recovery, the client version must match the archive's agent
version exactly, including any build number. The local cloud definition
must record the region of the cloud hosting the cluster. See
`juju help add-k8s` for automatic discovery and `--region`.
To correct an existing personal cloud definition, set `host-cloud-region`
in its cloud definition file and supply the file with
`juju update-k8s <cloud-name> --client -f <file>`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/#recovering-a-controller