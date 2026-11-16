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

## Examples

Recover a controller using a backup archive and its matching assertion:

    juju recover production.tar.gz production.assert


## Details
Use a backup archive and its matching unsigned SHA-256 assertion to recover
a controller on a replacement machine or in a replacement Kubernetes namespace.

The client must be able to resolve the cloud named in the archive and
authenticate to provision on that provider. If the cloud is not already
available locally, add it with `juju add-cloud --client` or `juju add-k8s --client`.

For machine recovery, the client must match the archive's major and minor
version and, for a prerelease, its tag and prerelease number. The client
needs a local Juju SSH private key to connect to the replacement. Juju
installs the matching public key for machine access, not controller API
access.

For Kubernetes recovery, the client version must match the archive's agent
version exactly, including any build number. For a personal cloud, Juju
needs a local kubeconfig context with the same name as the cloud to detect
the host-cloud region or fall back to `other`. Without that context,
the cloud definition must explicitly record a host-cloud region. See
`juju help add-k8s` for initial discovery and `--region`.
To set the region on an existing personal cloud, add `host-cloud-region`
to its cloud definition file and supply the file with
`juju update-k8s <cloud-name> --client -f <file>`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/#recovering-a-controller
