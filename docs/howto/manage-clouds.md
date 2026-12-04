---
myst:
  html_meta:
    description: "Learn how to manage clouds in Juju: add new cloud definitions, list available clouds, and configure cloud access for both machine and Kubernetes environments."
---

(manage-clouds)=
# How to manage clouds

```{ibnote}
See also: {ref}`cloud`
```

(add-a-cloud)=
## Add a cloud

Add a new definition to your client before using it for bootstrap. To make a definition available for models on an existing controller, add it to that controller. A definition you add on the client is stored in `clouds.yaml` in the {ref}`Juju data directory <envvar-juju-data>`.

(add-a-machine-cloud)=
### Add a machine cloud

```{ibnote}
See also: {ref}`Adding a cloud <adding-a-cloud>`
```

To add a machine cloud, first check the {ref}`list of supported machine clouds <list-of-supported-machine-clouds>` for the fields and prerequisites for your cloud. For a public cloud or local LXD, run `juju clouds --client --all` to see whether your client already has the definition. If it does, you can skip adding it to the client.

Next, choose where to add the definition. To enter a new private cloud definition on your client, run:

```text
juju add-cloud --client
```

Juju prompts for the cloud type, name, and connection and authentication settings. If you have a cloud definition file, give the name of its cloud entry and the file instead. To register the `staging-openstack` entry from `openstack.yaml` on an existing controller, run:

```text
juju add-cloud --controller <controller> staging-openstack ./openstack.yaml
```

If you added the cloud to a controller, check that it has the expected type and endpoints before creating a model there: `juju show-cloud --controller <controller> staging-openstack`.

```{ibnote}
See more: {ref}`command-juju-add-cloud`, {ref}`command-juju-show-cloud`
```

````{dropdown} Example: Add a MAAS cloud from a YAML file

Save this cloud definition as `maas-cloud.yaml`, replacing the endpoint with your {ref}`MAAS API endpoint <maas-cloud>`. The name `my-maas` is the name Juju uses for the cloud.

```yaml
clouds:
  my-maas:
    type: maas
    auth-types: [oauth1]
    endpoint: http://maas.example.net:5240/MAAS
```

Add the cloud to your local client:

```text
juju add-cloud --client my-maas ./maas-cloud.yaml
```

```{ibnote}
See more: {ref}`command-juju-add-cloud`
```

To use this cloud for a controller, {ref}`add its MAAS credential <add-a-machine-cloud-credential>` before {ref}`bootstrapping a controller <bootstrap-a-controller>` with the same cloud name.

````

(add-a-kubernetes-cloud)=
### Add a Kubernetes cloud

```{ibnote}
See also: {ref}`Adding a cloud <adding-a-cloud>`
```

To add a Kubernetes cloud, first check the {ref}`list of supported Kubernetes clouds <list-of-supported-kubernetes-clouds>` for provider requirements. For local MicroK8s, run `juju clouds --client --all` to check whether the client already has the definition.

If you need to import the cluster, prepare a kubeconfig context that can grant full cluster permissions. Even for a client-only import, Juju sets up a cluster role with those permissions, a service account, a cluster role binding, and a token secret. Set `KUBECONFIG` if you keep the file outside the default location. The command uses the current context unless you select a different context or cluster.

Next, choose where to save the definition. Use `--client` to save it on your client or `--controller <controller>` to register it on an existing controller. When piping kubeconfig data, pass at least one of these flags explicitly.

Add `--skip-storage` only if you need to skip the cluster metadata query, including automatic detection of the cloud and region hosting the cluster. A missing storage class alone does not require the flag.

To import the current context into your client, run:

```text
juju add-k8s --client <cloud-name>
```

```{ibnote}
See more: {ref}`command-juju-add-k8s`
```

A missing storage class does not prevent import. If you plan to bootstrap a controller on this cloud, you can choose a storage class at bootstrap by defining a Kubernetes storage pool and using it as the model's default filesystem source:

```text
juju bootstrap <cloud name> --storage-pool name=ceph-rbd --storage-pool type=kubernetes --storage-pool storage-class=ceph-rbd --config storage-default-filesystem-source=ceph-rbd
```

(view-all-the-known-clouds)=
## View all the known clouds

```{ibnote}
See also: {ref}`Listing clouds <listing-clouds>`
```

To list known clouds, choose the source you want to inspect. Use `juju clouds --controller <controller>` to list definitions on that controller. To list everything on your client, include `--all` so the result shows public clouds even when you haven't registered credentials for them:

```text
juju clouds --client --all
```

````{dropdown} Example output

```text
You can bootstrap a new controller using one of these clouds...

Clouds available on the client:
Cloud        Regions  Default            Type   Credentials  Source    Description
aws          31       us-east-1          ec2    0            public    Amazon Web Services
aws-china    2        cn-north-1         ec2    0            public    Amazon China
aws-gov      2        us-gov-west-1      ec2    0            public    Amazon (USA Government)
azure        56       centralus          azure  0            public    Microsoft Azure
azure-china  4        chinaeast          azure  0            public    Microsoft Azure China
google       25       us-east1           gce    0            public    Google Cloud Platform
localhost    1        localhost          lxd    0            built-in  LXD Container Hypervisor
oracle       50       af-johannesburg-1  oci    0            public    Oracle Cloud Infrastructure
```

````

In the output, each line represents a cloud that Juju can interact with -- the cloud name (that you will have to use to interact with the cloud), the number of cloud regions Juju is aware of, the default region (for the current Juju client), the type/API used to control it, the number of credentials associated with a cloud, the source of the cloud, and a brief description.

Without target flags, `juju clouds` lists the client's definitions and also queries the current controller if one is selected. Without `--all`, it omits public clouds on the client that have no registered credentials.

```{ibnote}
See more: {ref}`command-juju-clouds`
```

(view-details-about-a-cloud)=
## View details about a cloud

```{ibnote}
See also: {ref}`Viewing a cloud <viewing-a-cloud>`
```

To inspect a cloud definition, pass its name to `juju show-cloud`. Select the client with `--client` or a named controller with `--controller <controller>`. To inspect your client's Azure definition, run:

```text
juju show-cloud --client azure
```

To check which configuration options the provider offers, add `--include-config`. It lists the available options, not the values the controller or model is using.

```{ibnote}
See more: {ref}`command-juju-show-cloud`
```

## Manage cloud regions

(view-all-the-known-regions)=
### View all the known regions

```{ibnote}
See also: {ref}`Cloud regions <cloud-regions>`, {ref}`Viewing a cloud <viewing-a-cloud>`
```

To list the regions in a cloud definition, pass the cloud name to `juju regions` and choose the client with `--client` or a named controller with `--controller <controller>`. To list the regions in your client's AWS definition, run:

```text
juju regions --client aws
```

````{dropdown} Example output (excerpt)
```text
Client Cloud Regions
us-east-1
us-east-2
us-west-1
us-west-2
ca-central-1
mx-central-1
```
````

```{ibnote}
See more: {ref}`command-juju-regions`
```


### Manage the default region

**Set the default region.** To set your client's preference, first {ref}`add a credential for the cloud <add-a-credential>`, then run `juju default-region` with the cloud and region names. For example:

```text
juju default-region aws eu-central-1
```

To clear the preference, omit the region and pass `--reset`. This does not change the cloud definition or set a region preference on a controller.

```{ibnote}
See more: {ref}`command-juju-default-region`
```

**Get the default region.** To get the current default region for a cloud, run the `default-region` command followed by the name of the cloud. For example:

```text
juju default-region azure-china
```

```{ibnote}
See more: {ref}`command-juju-default-region`
```

## Manage cloud credentials

See {ref}`manage-credentials`.

## Update a cloud

The procedure for how to update a cloud on Juju depends on whether the cloud is public or private.


(update-a-public-cloud)=
### Update a public cloud

```{ibnote}
See also: {ref}`Updating a cloud <updating-a-cloud>`
```

To refresh public cloud definitions, choose where to apply the refresh. Use `--controller <controller>` to refresh matching definitions already registered on a controller. To refresh your client's catalogue, run:

```text
juju update-public-clouds --client
```

If you refreshed a controller, check the output for individual update failures before relying on its definitions.

```{ibnote}
See more: {ref}`command-juju-update-public-clouds`
```

(update-a-private-cloud)=
### Update a private cloud

```{ibnote}
See also: {ref}`Updating a cloud <updating-a-cloud>`
```

To replace a private cloud definition from a file, first prepare a complete Juju cloud definition with all the settings you want to keep. For a definition on a controller, keep any regions that a model still uses or that have model defaults set.

Then run the update command for your cloud type. For a machine cloud on an existing controller, pass the cloud name and file to `juju update-cloud`:

```text
juju update-cloud --controller <controller> mymaas -f ./maas.yaml
```

To reuse the client's existing definition on the controller, omit `-f`. To update the client copy, use `--client` and supply the file.

```{ibnote}
See more: {ref}`command-juju-update-cloud`
```

For a Kubernetes cloud, use `juju update-k8s`. To replace a personal cloud definition on the client, use `--client` with `-f` and a Juju cloud definition file, not a kubeconfig. With `--controller <controller>`, you can omit `-f` to reuse a definition the client already knows. For a built-in cloud such as MicroK8s, update by name without a file.

To replace a controller's definition from a file, run:

```text
juju update-k8s --controller <controller> myk8s -f ./cloud.yaml
```

```{ibnote}
See more: {ref}`command-juju-update-k8s`
```

(remove-a-cloud)=
## Remove a cloud

```{ibnote}
See also: {ref}`Removing a cloud <removing-a-cloud>`, {ref}`removing-things`
```

To remove a definition from an existing controller, first check that no model still uses the cloud and {ref}`reset any cloud-wide or regional model defaults <command-juju-model-defaults>`. Successful removal also deletes the cloud's credentials on that controller.

Then choose the command for your cloud type. For a machine cloud, run:

```text
juju remove-cloud --controller <controller> lxd-remote
```

Use `--client` in place of `--controller <controller>` to remove a personal definition from the client. Public and built-in definitions remain available.

```{ibnote}
See more: {ref}`command-juju-remove-cloud`
```

For a Kubernetes cloud, use `juju remove-k8s`. To keep the local definition and credentials, target only the controller. To remove the local definition and credentials without removing the controller's copy, use `--client` alone.

```{warning}
With both `--client` and `--controller`, Juju attempts to clean up access on the Kubernetes cluster, then removes the local definition and credentials before requesting removal on the controller. If the controller refuses, the local definition and credentials stay deleted.
```

To remove the controller's definition, run:

```text
juju remove-k8s --controller <controller> myk8s
```

```{ibnote}
See more: {ref}`command-juju-remove-k8s`
```
