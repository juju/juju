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
| `--skip-storage` | false | Skip discovery of the cluster's storage defaults, host cloud and region |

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

    kubectl config view --raw | juju add-k8s --client myk8scloud --cluster-name=my_cluster_name



## Details

Creates a user-defined cloud based on a Kubernetes cluster.

The new Kubernetes cloud can then be used to bootstrap into, or it
can be added to an existing controller.

Specify a non default kubeconfig file location using `$KUBECONFIG` environment variable or pipe in file content from stdin.

The config file can contain definitions for different Kubernetes clusters,
use `--cluster-name` to pick which one to use.
It's also possible to select a context by name using `--context-name`.

Use a kubeconfig context that can grant full cluster permissions. Juju sets up a
cluster role with those permissions, a service account, a cluster role binding
and a token secret, even for a client-only import.

Juju queries the cluster to detect its hosting cloud, region and
recommended storage defaults. Use `--cloud` to specify a host
cloud, or `--region <cloud>/<region>` to specify the host cloud
and region. When passing both flags, give just the region name to
`--region`.

If Juju finds no suitable storage class, it still adds the cloud with a
warning. At bootstrap, you can nominate a class by scheduling a Kubernetes
storage pool and setting `storage-default-filesystem-source` to that pool.

Use `--skip-storage` to skip the cluster metadata query, including
automatic detection of the host cloud and region.

Specify a destination with `--client`, `--controller`, or both
when piping kubeconfig on stdin.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/