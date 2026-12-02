---
myst:
  html_meta:
    description: "Create, configure, list, and manage storage pools in Juju. Customize storage attributes for AWS EBS, LXD, and other providers."
---

(manage-storage-pools)=
# How to manage storage pools

```{ibnote}
See also: {ref}`storage-pool`
```

This document shows how to work with storage pools.

(create-a-storage-pool)=
## Create a storage pool

```{ibnote}
See also: {ref}`Creating a storage pool <creating-a-storage-pool>`, {ref}`Storage pool names <storage-pool-names>`
```

First, check if your provider supports any storage configuration attributes. For example, in the case of AWS, the `ebs` storage provider supports several configuration attributes, including `volume-type`, which selects the volume type, and `iops`, which indicates the IOPS per GiB.

```{ibnote}
See more: {ref}`storage-provider-ebs`, [Wikipedia | IOPS](https://en.wikipedia.org/wiki/IOPS)
```

Second, to create an EBS pool on an AWS model, pass the pool name, the provider and the attributes to `juju create-storage-pool`. This pool requests 30 IOPS per GiB:

```text
juju create-storage-pool iops ebs volume-type=provisioned-iops iops=30
```

```{ibnote}
See more: {ref}`command-juju-create-storage-pool`
```

(view-the-available-storage-pools)=
## View the available storage pools

```{ibnote}
See also: {ref}`Listing storage pools <listing-storage-pools>`
```

To view the available storage pools, use the `storage-pools` command:

```text
juju storage-pools
```

```{note}
A new model already has pools from its storage providers -- see {ref}`default-storage-pools`. Don't be surprised to see entries you didn't create.
```

To inspect a single pool's provider and attributes, give its name with `--name`. For example:

```text
juju storage-pools --name rootfs
```

```{ibnote}
See more: {ref}`command-juju-storage-pools`
```

(view-the-default-storage-pool)=
## View the default storage pool

```{ibnote}
See also: {ref}`default-storage-pools`
```

To find out the default storage pool for your block-type / filesystem-type, run the `model-config` command followed by the `storage-default-block-source` / `storage-default-filesystem-source` key. For example:

```text
juju model-config storage-default-block-source
```

```{ibnote}
See more: {ref}`command-juju-model-config`, {ref}`model-config-storage-default-block-source`, {ref}`model-config-storage-default-filesystem-source`
```

(update-a-storage-pool)=
## Update a storage pool

```{ibnote}
See also: {ref}`Updating a storage pool <updating-a-storage-pool>`
```

To update a storage pool, first check its current attributes with `storage-pools --name <name>`, then run `update-storage-pool` with the pool's name and every attribute it should have after the update. Before changing the provider, check that the pool is not {ref}`in use <storage-pools-in-use>` -- a provider change on an in-use pool fails -- then add `type=<provider>`.

```{warning}
Omitting an attribute clears it -- even when you give only `type=<provider>` to change the provider. List every attribute you want to keep.
```

For example, the EBS pool named `scratch-storage` currently uses `volume-type=io1` for provisioned IOPS. To raise its `iops` without losing that, repeat `volume-type`:

```text
juju storage-pools --name scratch-storage
juju update-storage-pool scratch-storage volume-type=io1 iops=5000
```

```{ibnote}
See more: {ref}`command-juju-update-storage-pool`
```

---

(remove-a-storage-pool)=
## Remove a storage pool

```{ibnote}
See also: {ref}`Removing a storage pool <removing-a-storage-pool>`
```

To remove a storage pool:

1. Check that the pool is not {ref}`in use <storage-pools-in-use>`. If the pool is a model default, change that default with {ref}`command-juju-model-config`.

2. Remove the pool with `remove-storage-pool <name>`. For example, to remove the pool named `test-pool`:

   ```text
   juju remove-storage-pool test-pool
   ```

```{ibnote}
See more: {ref}`command-juju-remove-storage-pool`
```
