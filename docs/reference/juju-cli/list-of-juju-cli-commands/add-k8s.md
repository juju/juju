(command-juju-add-k8s)=
# `juju add-k8s`
> See also: [remove-k8s](#command-juju-remove-k8s)

## Summary
Adds a Kubernetes endpoint and credential to Juju.

## Usage
```text
juju add-k8s [options] <k8s name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--cloud` |  | Specify the Kubernetes cluster cloud |
| `--cluster-name` |  | Specify the Kubernetes cluster to import |
| `--context-name` |  | Specify the Kubernetes context to import |
| `--credential` |  | Reserved for Google Kubernetes Engine (GKE) discovery; unavailable for kubeconfig imports |
| `--region` |  | Specify the Kubernetes cluster region or cloud/region |
| `--skip-storage` | false | Skip storage provisioning for clusters that don't have storage |

## Examples

When your kubeconfig file is in the default location:

    juju add-k8s myk8scloud
    juju add-k8s myk8scloud --client
    juju add-k8s myk8scloud --controller mycontroller
    juju add-k8s --context-name mycontext myk8scloud
    juju add-k8s myk8scloud --region cloudNameOrCloudType/someregion
    juju add-k8s myk8scloud --cloud cloudNameOrCloudType
    juju add-k8s myk8scloud --cloud cloudNameOrCloudType --region=someregion

To add a Kubernetes cloud using data from your kubeconfig file, when this file is not in the default location:

    KUBECONFIG=path-to-kubeconfig-file juju add-k8s myk8scloud --cluster-name=my_cluster_name

To add a Kubernetes cloud using data from kubectl, when your kubeconfig file is not in the default location:

    kubectl config view --raw | juju add-k8s myk8scloud --cluster-name=my_cluster_name --client



## Details

Creates a user-defined cloud based on a Kubernetes cluster.

The new Kubernetes cloud can then be used to bootstrap into, or it
can be added to an existing controller.

Specify a non default kubeconfig file location using `$KUBECONFIG` environment variable or pipe in file content from stdin.

The config file can contain definitions for different Kubernetes clusters,
use `--cluster-name` to pick which one to use.
It's also possible to select a context by name using `--context-name`.

When running `add-k8s` the underlying cloud/region hosting the cluster needs to be
detected to enable storage to be correctly configured. If the cloud/region cannot
be detected automatically, use either
  `--cloud <cloudType|cloudName> `to specify the host cloud
or
  `--region <cloudType|cloudName>/<someregion>` to specify the host
  cloud type and region.

Region is strictly necessary only when adding a Kubernetes cluster to a JAAS controller.
When using a standalone Juju controller, usually just `--cloud` is required.

Once Juju is aware of the underlying cloud type, it looks for a suitably
configured storage class to provide workload storage. A cluster where none is
found is still added, with a warning: the storage class is nominated at
bootstrap time, by scheduling a Kubernetes storage pool and setting the
`storage-default-filesystem-source` model configuration to that pool.

If the cluster does not have a storage provisioning capability, use the
`--skip-storage` option to add the cluster without any workload storage configured.

The selected kubeconfig context must permit creating an administrative
service account and cluster role binding in the cluster; the resulting
credential is stored under the same name as the cloud. When piping
kubeconfig data from stdin, specify `--client`, `--controller`, or both.