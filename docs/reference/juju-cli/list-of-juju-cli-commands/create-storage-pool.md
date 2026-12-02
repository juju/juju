(command-juju-create-storage-pool)=
# `juju create-storage-pool`
> See also: [remove-storage-pool](#command-juju-remove-storage-pool), [update-storage-pool](#command-juju-update-storage-pool), [storage-pools](#command-juju-storage-pools)

## Summary
Create or define a storage pool.

## Usage
```text
juju create-storage-pool [options] <name> [<provider>] [<key>=<value> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

Create an EBS pool named `ebsrotary`:

    juju create-storage-pool ebsrotary ebs volume-type=standard

Create a pool named `gcepd` using a GCE persistent-disk storage class on a Kubernetes model:

    juju create-storage-pool gcepd storage-class=standard storage-provisioner=kubernetes.io/gce-pd storage-mode=RWO


## Details

On a machine model, give the pool name followed by the storage provider.
On a Kubernetes model, omit the provider to use `kubernetes`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/storage-pool/