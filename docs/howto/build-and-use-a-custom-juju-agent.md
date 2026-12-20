---
myst:
  html_meta:
    description: "Build the Juju agent from source and bootstrap a controller that runs it, on machine clouds and on Kubernetes."
---

(build-and-use-a-custom-juju-agent)=
# Build and use a custom Juju agent

```{ibnote}
See also: {ref}`compile-and-run-juju-agents-on-different-architectures`
```

To test a change to Juju itself, build the agent from your source tree and
bootstrap a controller that runs it. On a machine cloud, `juju bootstrap` can
build the agent for you. On Kubernetes, you build an operator image and import it
into the cluster before you bootstrap.

These steps are for the `main` branch. If you're working on `4.1` or `3.6`, read
{ref}`custom-agent-older-branches` first.

## Prepare your machine

Use a Linux machine or virtual machine that you can easily replace, with at
least:

| | CPUs | Memory | Disk |
|---|---|---|---|
| Machine cloud | 4 | 12 GB | 40 GB |
| Kubernetes | 8 | 12 GB | 60 GB |

Install the build tools and Go:

```text
sudo apt install build-essential
sudo snap install go --channel=1.27/stable --classic
```

```{note}
Install Go before you run `make install-dependencies`, which otherwise tries to
install it from a channel that doesn't exist. See
[juju/juju#24124](https://github.com/juju/juju/issues/24124).
```

## Build Juju

In the root of your Juju source tree, run:

```text
make install-dependencies
make install
```

The binaries are installed in `~/go/bin`, unless you've set `GOBIN`. Put that
directory first in your `PATH`, so that `juju` is the client you built:

```text
export PATH=~/go/bin:$PATH
juju version
```

## Use your build on a machine cloud

These steps use LXD.

(custom-agent-lxd)=
### Set up LXD

```text
sudo snap install lxd
sudo lxd init --auto
sudo usermod -aG lxd $USER
```

Log out and back in, so that your user is in the `lxd` group.

### Bootstrap a machine controller

In the root of your Juju source tree, run:

```text
juju bootstrap localhost lxdtest --build-agent --build-snap
```

`--build-agent` builds the machine agent, `jujuagentd`. `--build-snap` builds the
snap that contains the controller, `jujud`. Without `--build-snap`, Juju might use
the published snap, which doesn't include your changes.

The first bootstrap takes much longer than later ones, because Snapcraft has to
build the whole snap. If it fails with `configuring machine: cancelled`, it ran
out of time. Try again with `--config bootstrap-timeout=3600`.

```{ibnote}
See more: {ref}`command-juju-bootstrap`
```

### Check the machine controller

Find the name of the controller's container with `lxc list`, then run:

```text
lxc exec <container> -- snap list jujud
lxc exec <container> -- sh -c 'sha256sum /var/lib/juju/tools/*/jujuagentd'
sha256sum ~/go/bin/jujuagentd
```

If the controller is running your build, the `jujud` snap has a local revision,
such as `x1`, and the `jujuagentd` checksums are all the same.

### Test another change

Run `make install`, then bootstrap another controller. Upgrading the existing
controller with `juju upgrade-controller --build-agent` doesn't work on `main`
yet. See [juju/juju#24172](https://github.com/juju/juju/issues/24172).

## Use your build on Kubernetes

`--build-agent` doesn't work on Kubernetes. Instead, use the `make` target for
your cluster to build the operator image and import it:

| Cluster | Target |
|---|---|
| Canonical Kubernetes | `ck8s-operator-update` |
| MicroK8s | `microk8s-operator-update` |
| K3s | `k3s-operator-update` |
| minikube | `minikube-operator-update` |
| Charmed Kubernetes, in the model named by `JUJU_K8S_MODEL` | `local-operator-update` |

These steps use Canonical Kubernetes.

### Set up Canonical Kubernetes

Install Podman and Canonical Kubernetes:

```text
sudo apt install podman
sudo snap install k8s --classic
sudo k8s bootstrap
sudo k8s status --wait-ready
```

```{warning}
Don't install Docker on the same machine, and don't change the cluster's
`containerd` path, even though {ref}`cloud-canonical-k8s` suggests it. The `make`
target only imports the image into the default path, which Docker also uses.
```

Add the cluster to your Juju client:

```text
sudo k8s kubectl config view --raw | juju add-k8s ck8s --client
```

```{ibnote}
See more: {ref}`command-juju-add-k8s`
```

### Bootstrap a Kubernetes controller

The operator image is built with Rockcraft, which needs LXD. If you haven't
already, {ref}`set up LXD <custom-agent-lxd>`. Then install Rockcraft:

```text
sudo snap install rockcraft --classic
```

In the root of your Juju source tree, build and import the image, then bootstrap:

```text
make ck8s-operator-update
juju bootstrap ck8s ctest
```

```{warning}
Don't set `JUJU_BUILD_NUMBER` on `main`. The agent in the image ignores it, so its
version doesn't match the client's and the bootstrap never finishes. See
[juju/juju#24125](https://github.com/juju/juju/issues/24125).
```

If the bootstrap times out, the cluster might not have enough disk space for the
controller's storage. To find out, bootstrap again with `--keep-broken`, then look
at the cluster's events:

```text
sudo k8s kubectl -n controller-ctest get events
```

### Check the Kubernetes controller

Compare the image that the controller is running with the one you built:

```text
sudo k8s kubectl -n controller-ctest describe pod controller-0 | grep 'Image ID'
podman images --no-trunc ghcr.io/juju/jujud-operator
```

If the controller is running your build, the ID from `podman` is also in the pod's
list. An ID that starts with `ghcr.io/juju/jujud-operator` means that the cluster
downloaded a published image instead.

(custom-agent-older-branches)=
## Use an older branch

The steps are the same on `4.1` and `3.6`, except for:

| | `main` | `4.1` | `3.6` |
|---|---|---|---|
| Go channel | `1.27/stable` | `1.27/stable` | `1.26/stable` |
| Machine agent | `jujuagentd` | `jujuagentd` | `jujud` |
| Controller | `jujud` | `jujuagentd` | `jujud` |
| Machine bootstrap options | `--build-agent --build-snap` | `--build-agent` | `--build-agent` |
| Operator image built with | Rockcraft | Podman | Podman |

On Kubernetes, you don't need Rockcraft or LXD. Set `JUJU_BUILD_NUMBER` when you
build the image:

```text
JUJU_BUILD_NUMBER=1 make ck8s-operator-update
```

To check that a controller is running your build, run `juju controllers`. The
version ends with a build number, such as the last `.1` in `3.6.32.1`. Released
versions don't have one. On Kubernetes, use this instead of comparing image IDs,
because the IDs don't match on these branches.

On both branches, you can also upgrade a machine controller to a new build,
instead of bootstrapping another one:

```text
juju upgrade-controller --build-agent
```

```{ibnote}
See more: {ref}`command-juju-upgrade-controller`
```

If you build more than one branch on the same machine, set a different `GOBIN` and
`JUJU_DATA` for each, so that they don't replace each other's binaries and
controllers. Before you bootstrap LXD from the second `JUJU_DATA`, copy
`credentials.yaml` into it from the first.
