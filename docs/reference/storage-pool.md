---
myst:
  html_meta:
    description: "Juju storage pool reference: what a storage pool is, its names, default pools and use, and what the controller accepts and refuses when pools are created, listed, updated and removed."
---

(storage-pool)=
# Storage pool

```{ibnote}
See also: {ref}`Juju CLI | Manage storage pools <manage-storage-pools>`, {ref}`Terraform Provider for Juju | Manage storage pools <tfjuju:manage-storage-pools>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Storage pool in a deployment
:caption: A storage pool holds the settings Juju uses to provision storage. Here the application's charm asks for storage. Juju uses the pool named in the application's storage directive, or the model default if the directive names no pool. Juju provisions a storage instance from that pool and attaches it to a unit. The unit's own storage directive supplies omitted settings when you add storage to the unit later.
:alt: The model has two layers. “What you declare” shows the application linked to its storage directive; both the directive and the model default point to the pool. “What Juju provisions” shows the application running as a unit with a storage instance supplied by the pool.
```

In Juju, a **storage pool** is a named set of attributes that a {ref}`model <model>` uses to provision storage with a particular {ref}`storage provider <storage-provider>`. A {ref}`user <user>` {ref}`creates <creating-a-storage-pool>` a pool once. When a {ref}`client <client>` requests {ref}`storage <storage>` for an {ref}`application <application>`, it can give a {ref}`pool name <storage-pool-names>` in the application's {ref}`storage directive <storage-directive>`. If the application's directive names no pool, Juju uses the {ref}`model default <default-storage-pools>` for the requested kind of storage.

A user can {ref}`list <listing-storage-pools>`, {ref}`update <updating-a-storage-pool>` and {ref}`remove <removing-a-storage-pool>` pools in the model. A pool is {ref}`in use <storage-pools-in-use>` while a storage directive or model default refers to it, or while storage provisioned from it exists. A user cannot remove an in-use pool or change its provider.

(storage-pool-names)=
## Storage pool names

A pool name must have 1 to 128 characters, all of them ASCII letters, digits or hyphens. It must start with a letter and end with a letter or digit. A name must also be unique. A model cannot have two pools with the same name.

The controller refuses a name that breaks these rules when a user creates or updates a pool, or lists pools by name.

(default-storage-pools)=
## Default storage pools

```{ibnote}
See also: {ref}`Juju CLI | View the default storage pool <view-the-default-storage-pool>`
```

A new model already contains pools supplied by its storage providers. For example, a new machine model includes pools named `rootfs` and `tmpfs`. The cloud-specific providers are listed under {ref}`List of supported clouds <list-of-supported-clouds>` > your cloud > Storage.

A pool being present does not make it the one Juju uses when an application's storage directive names no pool. The model selects a default separately for {ref}`block storage <model-config-storage-default-block-source>` and {ref}`filesystem storage <model-config-storage-default-filesystem-source>`. Check the default source for the kind of storage the application requests.

(storage-pools-in-use)=
## Storage pools in use

A pool is in use while any of these refers to it:

- A storage instance in the model.
- A storage directive of an application in the model.
- A storage directive of a unit in the model.
- The model's default pool for block storage or for filesystem storage, whether set with the {ref}`storage-default-block-source <model-config-storage-default-block-source>` or {ref}`storage-default-filesystem-source <model-config-storage-default-filesystem-source>` model configuration key, or recorded by Juju as the default for the model.

A user cannot remove an in-use pool or change its provider, but can still replace its attributes.

(creating-a-storage-pool)=
## Creating a storage pool

```{ibnote}
See also: {ref}`Juju CLI | Create a storage pool <create-a-storage-pool>`, [Terraform Provider for Juju | Create a storage pool](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-storage-pools/#create-a-storage-pool)
```

Creating a pool adds a named set of attributes for a storage provider to the model. The {ref}`name <storage-pool-names>` must be unique and the provider must exist in the model (available providers depend on the {ref}`cloud <cloud>`; machine clouds include `rootfs`, `tmpfs` and `loop`; `kubernetes` accepts attributes such as `storage-class` and `storage-mode`). The provider validates its own attributes; if creation fails with an unknown error, the controller log records the provider's reason. For cloud-specific provider attributes, see {ref}`List of supported clouds <list-of-supported-clouds>` > your cloud > Storage.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`.

(listing-storage-pools)=
## Listing storage pools

```{ibnote}
See also: {ref}`Juju CLI | View the available storage pools <view-the-available-storage-pools>`, [Terraform Provider for Juju | List storage pools](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-storage-pools/#list-storage-pools)
```

Listing pools returns each matching pool's name, storage provider and attributes. Without a filter, the list includes every pool in the model, including provider defaults.

You can filter by valid {ref}`pool names <storage-pool-names>`, existing providers, or both (when both are given, a pool must match both). Valid names that match no pool are omitted; an empty result is not an error.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`, or with {ref}`controller superuser access <user-access-controller-superuser>`.

(updating-a-storage-pool)=
## Updating a storage pool

```{ibnote}
See also: {ref}`Juju CLI | Update a storage pool <update-a-storage-pool>`, [Terraform Provider for Juju | Update a storage pool](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-storage-pools/#update-a-storage-pool)
```

Updating a pool replaces its attributes and can change its provider. Give the {ref}`name <storage-pool-names>` of an existing pool and its new attributes, plus a different storage provider if needed (changing the provider is refused while the pool is {ref}`in use <storage-pools-in-use>`). Any omitted attribute is cleared; the controller accepts an empty attribute set if the provider allows it.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`.

(removing-a-storage-pool)=
## Removing a storage pool

```{ibnote}
See also: {ref}`Juju CLI | Remove a storage pool <remove-a-storage-pool>`, [Terraform Provider for Juju | Remove a storage pool](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-storage-pools/#remove-a-storage-pool)
```

Removing a pool deletes its settings from the model, not any storage provisioned from it. Removal is refused while the pool is {ref}`in use <storage-pools-in-use>`.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`.
