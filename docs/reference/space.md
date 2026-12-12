---
myst:
  html_meta:
    description: "Juju network spaces: subnet membership, cloud discovery, and the rules for creating, viewing, changing, and removing spaces."
---

(space)=
# Space

```{ibnote}
See also: {ref}`Juju CLI | Manage spaces <manage-spaces>`, {ref}`Terraform Provider for Juju | Manage spaces <tfjuju:manage-spaces>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Space references and membership
:caption: A Juju space gives a group of subnets one name. In this model, an application endpoint binding and a machine space constraint each use db-space to refer to both subnets.
:alt: In one Juju model, an application endpoint binding and a machine space constraint both name db-space. The space contains subnets 10.0.1.0/24 and 10.0.2.0/24.
```

In Juju, a space is a named group of {ref}`subnets <subnet>` in a {ref}`model <model>`. Grouping subnets into a space lets you refer to them by one name in an {ref}`application endpoint binding or a machine constraint <spaces-as-constraints-and-bindings>`.

Juju can {ref}`create <creating-a-space>`, {ref}`reload <reloading-spaces>`, {ref}`list <listing-spaces>` and {ref}`inspect <inspecting-a-space>` spaces. Juju can also {ref}`rename a space <renaming-a-space>`, {ref}`move subnets between spaces <moving-subnets-between-spaces>` and {ref}`remove a space <removing-a-space>`. {ref}`Which operations Juju supports <space-support-by-model-and-cloud>` depends on the type of model and its {ref}`cloud <cloud>`.

(space-membership)=
## Space membership

A subnet belongs to one space at a time. A space can contain one or more subnets, or none.

Juju creates a built-in space named `alpha` in every model, even if it has no subnets to assign there. When a cloud reports subnets but not spaces, Juju puts newly discovered subnets in `alpha` when it {ref}`reloads spaces <reloading-spaces>`. `alpha` cannot be renamed or removed.

(spaces-as-constraints-and-bindings)=
## Spaces as constraints and bindings

```{ibnote}
See also: [Juju CLI | Change space bindings for an application](../howto/manage-applications.md#change-space-bindings-for-an-application), {ref}`Terraform Provider for Juju | Change space bindings for an application <tfjuju:change-space-bindings-for-an-application>`
```

A {ref}`spaces constraint <constraint-spaces>` names spaces that a machine is required to use or to avoid. An {ref}`application endpoint <application-endpoint>` binding names the space the application uses for that endpoint.

The {ref}`default-space <model-config-default-space>` model setting names a default space for application bindings. The controller's {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>` setting names a space for management traffic. These settings refer to a space by name.

(support-for-spaces-in-juju-providers)=
(space-support-by-model-and-cloud)=
## Space support by model and cloud

Which space operations Juju supports depends on the type of model and the cloud's networking capabilities.

| Operation | Machine model | Kubernetes model |
| --- | --- | --- |
| {ref}`List <listing-spaces>` or {ref}`inspect <inspecting-a-space>` | Supported | Supported |
| {ref}`Reload <reloading-spaces>` | If the cloud exposes networking to Juju | If the cloud exposes networking to Juju |
| {ref}`Create <creating-a-space>` | If the cloud supports spaces | Unavailable |
| {ref}`Rename <renaming-a-space>`, {ref}`move subnets <moving-subnets-between-spaces>`, or {ref}`remove <removing-a-space>` | If the cloud supports spaces and does not supply its own | Unavailable |

When the cloud supplies its own spaces, Juju refuses to rename or remove spaces or move subnets between them, even for spaces created through Juju.

Cloud networking: {ref}`MAAS networking behavior <maas-machine-networking-behavior>` · {ref}`List of supported clouds <list-of-supported-clouds>`.

(creating-a-space)=
## Creating a space

```{ibnote}
See also: {ref}`Juju CLI | Add a space <add-a-space>`, [Terraform Provider for Juju | Create a space](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-spaces/#create-a-space)
```

Creating a space requires a machine model whose cloud supports spaces (for example, {ref}`Amazon EC2 <ec2-machine-networking-behavior>`). Juju adds the space only to that model, under a name not already in use there.

A client can leave the new space empty or supply CIDRs of existing subnets. Juju assigns the matching subnets to the new space, including when a CIDR matches more than one subnet. If a CIDR has no match, Juju does not create the space or change the assignments.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>`.

(reloading-spaces)=
## Reloading spaces

```{ibnote}
See also: {ref}`Juju CLI | Reload spaces <reload-spaces>`
```

Reloading refreshes Juju's view of the cloud's spaces or subnets. It requires a cloud that exposes networking to Juju. What changes depends on what the cloud supplies:

- When the cloud supplies spaces, Juju matches them by the IDs the cloud reports, keeps their existing names in the model and assigns their reported subnets to them. This can undo local subnet assignments. Juju keeps `alpha`, but it can remove other spaces the cloud no longer reports if no removal dependency prevents it.
- When the cloud supplies subnets but not spaces, as on Kubernetes, Juju keeps the space assignments of matched subnets and places subnets with no existing match in `alpha`.

Juju rejects duplicate subnet ranges within the same cloud network in one discovery batch. This check does not reject the same range in different cloud networks. A failed reload can leave changes that Juju already saved in the model.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>`.

(listing-spaces)=
## Listing spaces

```{ibnote}
See also: {ref}`Juju CLI | List spaces <list-spaces>`, [Terraform Provider for Juju | List spaces](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-spaces/#list-spaces)
```

Listing spaces returns the names, IDs and associated subnets of the spaces in the model, including on clouds where Juju cannot create spaces.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.

(viewing-a-space)=
(inspecting-a-space)=
## Inspecting a space

```{ibnote}
See also: {ref}`Juju CLI | Inspect a space <inspect-a-space>`
```

Juju looks up a space by name. It returns the space ID and subnets, the applications with endpoints bound to the space and a reported machine count based on distinct network nodes with addresses on those subnets. A valid name that has no match in the model returns a not-found error.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.

(renaming-a-space)=
## Renaming a space

```{ibnote}
See also: {ref}`Juju CLI | Rename a space <rename-a-space>`
```

In a {ref}`machine model where Juju manages spaces <space-support-by-model-and-cloud>`, renaming changes a space's name without changing its ID or subnet membership. The new name must be unused in the model, and the old name cannot be `alpha`. A space cannot be renamed while a model, application or machine space constraint refers to its name.

Renaming does not update the {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>` or {ref}`default-space <model-config-default-space>` setting. If either setting named the old space, it still holds the old name.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>`.

(moving-subnets-between-spaces)=
## Moving subnets between spaces

```{ibnote}
See also: {ref}`Juju CLI | Move a subnet to another space <move-a-subnet-to-another-space>`, [Terraform Provider for Juju | Assign a subnet to a space](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-spaces/#assign-a-subnet-to-a-space)
```

In a {ref}`machine model where Juju manages spaces <space-support-by-model-and-cloud>`, Juju can assign existing subnets to another space. Juju reports the destination and the subnets that actually moved, including their CIDRs and previous spaces.

Juju checks the move against the machines in the model. For each space required by a machine's constraints or the bindings of its applications, the machine must have an address on a subnet that is not moving. An unmet requirement elsewhere in the model can block the move. An address the move would bring into the destination does not count towards this check. Juju also checks that the move does not put a machine's address into a space that its constraints exclude. Forcing a move logs these conflicts and bypasses the checks.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>`.

(removing-a-space)=
## Removing a space

```{ibnote}
See also: {ref}`Juju CLI | Remove a space <remove-a-space>`, [Terraform Provider for Juju | Remove a space or subnet assignment](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-spaces/#remove-a-space-or-subnet-assignment)
```

In a {ref}`machine model where Juju manages spaces <space-support-by-model-and-cloud>`, you can remove a space except for `alpha` or a space whose name matches the controller's {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>` setting. Forcing removal does not override either protection.

For other spaces, Juju reports the dependencies that prevent ordinary removal: model or application space constraints, application default bindings, explicit endpoint bindings and endpoint exposure settings. Forcing removal bypasses these restrictions. Machine space constraints do not block removal and are not reported in a removal preview.

The model's `default-space` setting does not block removal and is not updated by it. If the setting still names the removed space, Juju uses `alpha` for new applications that rely on the model default.

When Juju removes a space, it:

- Moves its subnets to `alpha`.
- Drops model, application and machine space constraints that name the removed space.
- Resets application default bindings and endpoint exposure settings that refer to the space to `alpha`.
- Clears explicit bindings to the space on regular and extra endpoints, which then use their respective application's default binding.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>`.

