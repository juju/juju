---
myst:
  html_meta:
    description: "Understand Juju cloud definitions, regions, access, and what happens when you add, inspect, update or remove a cloud."
---

(cloud)=
# Cloud

```{ibnote}
See also: {ref}`Juju CLI | Manage clouds <manage-clouds>`, {ref}`Terraform Provider for Juju | Manage clouds <tfjuju:manage-clouds>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Cloud infrastructure and definition
:caption: A cloud supplies the infrastructure on which a Juju model's application units run. A cloud definition describes how to reach that infrastructure. Here, the definition is registered on a controller.
:alt: A cloud definition inside the controller describes how to reach a cloud, which provides infrastructure for units in a model.
```

```{toctree}
:hidden:

cloud/list-of-supported-clouds/index
```

In Juju, a cloud is the infrastructure on which a {ref}`model <model>`'s {ref}`application units <unit>` run. In a {ref}`machine cloud <machine-cloud>`, units run on bare-metal servers, virtual machines, or system containers. In a {ref}`Kubernetes cloud <kubernetes-cloud>`, they run in pods on an existing cluster.

A {ref}`cloud definition <cloud-definition>` tells Juju which provider to use and how to reach the cloud. You can provide a definition to a {ref}`client <client>`, a {ref}`controller <controller>`, or both. A client can use its definition to bootstrap a controller on that cloud. An existing controller uses its own {ref}`registered definition <adding-a-cloud>` to reach a cloud for its models.

(cloud-access-levels)=
## Cloud access levels

Cloud access applies to one cloud registered with a controller. The two levels, in increasing order, are `add-model` and `admin`. The user who registers the cloud receives `admin`.

(user-access-cloud-add-model)=
### Cloud `add-model` access

A user with `add-model` may create a {ref}`model <model>` on this cloud. The grant supplies neither a {ref}`cloud credential <credential>` nor any access to an existing model.

(user-access-cloud-admin)=
### Cloud `admin` access

A cloud administrator can create models on the cloud, {ref}`change other users' cloud access <changing-cloud-access>` and remove the cloud.

(cloud-types)=
(types-of-clouds)=
## Kinds of clouds

Juju works with two kinds of cloud: machine clouds and Kubernetes clouds.

(machine-cloud)=
### Machine cloud

A **machine cloud** is a cloud that provides machine-level infrastructure. Juju uses the cloud API to provision or allocate machines (bare metal, virtual machines, or system containers), plus the networking and storage resources those machines require.

```{ibnote}
See more: {ref}`List of supported machine clouds <list-of-supported-machine-clouds>`
```

(kubernetes-cloud)=
### Kubernetes cloud

A **Kubernetes cloud** is a cloud backed by an existing Kubernetes cluster. Juju uses the Kubernetes API to deploy and manage applications in that cluster, rather than provisioning machine-level infrastructure directly.

```{ibnote}
See more: {ref}`List of supported Kubernetes clouds <list-of-supported-kubernetes-clouds>`
```

(cloud-definition)=
## Cloud definition

A cloud definition tells Juju how to connect to the cloud. Its `type` field identifies the provider, such as `lxd` or `ec2`. The {ref}`supported cloud references <list-of-supported-clouds>` give the fields and values for each provider. A {ref}`credential <credential>` supplies authentication material separately from the definition.

At bootstrap, Juju can use model settings from the cloud definition to seed defaults for the bootstrap cloud. Settings for the selected region override cloud-wide settings, and explicit model defaults supplied at bootstrap can override both. Registering or updating a definition on an existing controller does not set model defaults. On that controller, {ref}`model configuration <list-of-model-configuration-keys>` defaults are managed separately from the cloud definition.

(cloud-regions)=
## Cloud regions

A region is a named location in a cloud definition. Juju records the region selected for a model when one is assigned. If the stored definition for that region has any endpoints, Juju uses its stored endpoint settings as a group. If it has no endpoints, Juju uses the cloud-level endpoints.

If a controller receives a new or replacement definition with no regions, it supplies a region named `default`.

(adding-a-cloud)=
## Adding a cloud

```{ibnote}
See also: {ref}`Juju CLI | Add a cloud <add-a-cloud>`, {ref}`Terraform Provider for Juju | Add a cloud <tfjuju:add-a-cloud>`
```

Adding a cloud registers its definition under a new name on the controller. The controller rejects a name it already has and grants the registering user {ref}`cloud admin access <user-access-cloud-admin>` on a newly added cloud.

By default, the controller accepts the following machine-cloud types, based on the type of cloud where it was bootstrapped:

| Controller's cloud type | Machine-cloud types it accepts |
| --- | --- |
| Kubernetes or LXD | LXD, MAAS, OpenStack |
| MAAS | MAAS, OpenStack |
| OpenStack | OpenStack |
| Other types | None |

<!-- Keep this table in sync with CurrentWhiteList in cloud/whitelist.go. -->

A caller can override this check for a machine cloud. Overriding it does not establish that the controller can reach or use the cloud. The check does not apply when adding a Kubernetes cloud.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.

(listing-clouds)=
## Listing clouds

```{ibnote}
See also: {ref}`Juju CLI | View all the known clouds <view-all-the-known-clouds>`
```

A controller superuser receives the definitions registered on that controller. For other users, the controller checks cloud access for each definition. A missing grant can make the request fail instead of returning a shorter list.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`, or a user with at least {ref}`cloud add-model access <user-access-cloud-add-model>` on each cloud the controller checks.

(viewing-a-cloud)=
## Viewing a cloud

```{ibnote}
See also: {ref}`Juju CLI | View details about a cloud <view-details-about-a-cloud>`, {ref}`Juju CLI | View all the known regions <view-all-the-known-regions>`
```

A lookup by name can return the registered definition, including its regions, or return cloud information with access details. In the access details, an administrator sees the cloud's access list; other users see their own entry. An external user's entry can reflect inherited access. If the controller cannot read the access list or has no entries to return, the lookup for cloud information with access details fails.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>` or a user with at least {ref}`cloud add-model access <user-access-cloud-add-model>` can look up the definition. A {ref}`controller superuser <user-access-controller-superuser>` or user with {ref}`cloud admin access <user-access-cloud-admin>` can see the access list; other users need their own entry in the list to view the access details.

(updating-a-cloud)=
## Updating a cloud

```{ibnote}
See also: {ref}`Juju CLI | Update a private cloud <update-a-private-cloud>`, {ref}`Juju CLI | Update a public cloud <update-a-public-cloud>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Rejected cloud update
:caption: A rejected update leaves the entire cloud definition unchanged. Here, the replacement changes an endpoint and omits a region a model still uses. If you look up the definition afterward, the controller returns the old endpoint and the region.
:alt: The client sends a replacement with a new endpoint and without the East region. The controller rejects it because East is in use. An optional lookup returns the old endpoint and East.
```

An update replaces the controller's existing cloud definition. The cloud type stays the same, and the update does not change the cloud's credentials or access grants.

The replacement removes regions omitted from the new definition. If a model, including the controller model, still uses an omitted region, or model defaults are set for that region, Juju rejects the update and keeps the previous definition.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.

(changing-cloud-access)=
## Changing cloud access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's cloud access <change-a-users-cloud-access>`
```

Changing the grant updates the user's direct access to a cloud registered on one controller. A user cannot change their own cloud access; another authorized administrator must make the change.

**Who can do this:** A {ref}`cloud admin <user-access-cloud-admin>` on this cloud or a {ref}`controller superuser <user-access-controller-superuser>`.

(granting-access-to-a-cloud)=
### Granting access to a cloud

Grant {ref}`cloud add-model access <user-access-cloud-add-model>` to let another user create models on that cloud, or {ref}`cloud admin access <user-access-cloud-admin>` to let them administer it and create models.

(revoking-access-to-a-cloud)=
### Revoking access to a cloud

Revoking `admin` from a direct cloud admin grant leaves `add-model` access. Revoking `add-model` removes the direct grant, including a direct `admin` grant. An external user can still inherit access through a grant to `everyone@external`.

(removing-a-cloud)=
## Removing a cloud

```{ibnote}
See also: {ref}`Juju CLI | Remove a cloud <remove-a-cloud>`
```

A controller refuses to remove a cloud while a model uses it or while cloud-wide or regional model defaults still refer to it. Successful removal deletes the definition, its regions, its access grants, and the cloud's {ref}`credentials <credential>` stored on that controller.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>` or a user with {ref}`cloud admin access <user-access-cloud-admin>` on that cloud.

