---
myst:
  html_meta:
    description: "Juju model reference: logical workspaces for applications, resources, and configuration. Learn controller and workload model types."
---

(model)=
# Model
```{ibnote}
See also: {ref}`manage-models`
```

In Juju, a **model**  is an abstraction that holds {ref}`applications <application>` and application supporting components -- {ref}`machines <machine>`, {ref}`storage <storage>`, {ref}`network spaces <space>`, {ref}`relations <relation>`, etc.

A model has a qualified name. The user qualifier distinguishes models with the same name; it does not confer {ref}`model admin access <user-access-model-admin>`.

A model runs on a {ref}`cloud <cloud>` managed by its {ref}`controller <controller>`. That cloud may differ from the controller's own cloud. When a model uses cloud credentials, it draws its authentication material from a {ref}`controller credential <model-credentials>` for that cloud.

One can deploy multiple applications to the same model. Thus, models allow the logical grouping of applications and infrastructure that work together to deliver a service or product.  Moreover, one can apply common {ref}`configurations <configuration>` to a whole model. As such, models allow the low-level storage, compute, network and software components to be reasoned about as a single entity as well.

(model-access-levels)=
## Model access levels

On a particular model, {ref}`model read access <user-access-model-read>` permits inspecting model status; {ref}`model write access <user-access-model-write>` also permits workload changes such as adding units. A {ref}`model admin <user-access-model-admin>` can also share the model. A {ref}`controller superuser <user-access-controller-superuser>` can administer it without an explicit model grant.

The authenticated user who creates a model receives model admin. Only a controller superuser can choose another user's qualifier for the model name; that choice does not transfer the creator's grant.

(listing-users-with-model-access)=
### Listing users with model access

```{ibnote}
See also: {ref}`Juju CLI | List users of a model <list-users-of-a-model>`
```

The model user list reports enabled users with direct grants and their last recorded connections to that model. After meeting the model read requirement, a model admin or controller superuser sees the full roster. Other callers can retrieve only their own direct entry. If a caller can request the list through {ref}`shared access <shared-access-for-external-users>` but has no direct entry and cannot see the full roster, the lookup reports that the user was not found on the model.

**Who can do this:** A signed-in user with at least {ref}`model read access <user-access-model-read>` on that model. {ref}`Controller superuser access <user-access-controller-superuser>` alone does not meet this requirement.

(changing-model-access)=
### Changing model access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's model access <change-a-users-model-access>`, [Terraform Provider for Juju | Manage access to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#manage-access-to-a-model)
```

Changing the grant updates the user's direct access to this model. An external user can retain {ref}`shared access on the same model <shared-access-for-external-users>` after their direct grant is removed. Revocation is subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>`.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` on this model or a {ref}`controller superuser <user-access-controller-superuser>`.

(keeping-an-active-model-administrator)=
### Keeping an active model administrator

Before removing or disabling a user, the controller checks that every model has another enabled user with an explicit {ref}`model admin grant <user-access-model-admin>`. Before revoking model access, the controller makes that check on the affected model. To count towards the check, a controller superuser must hold an explicit model admin grant.

## Model taxonomy

Models are of two types:

1. **The controller model (`controller`).** This is your Juju management model. A Juju deployment will have just one controller model, which is created by default when you create a controller (`juju bootstrap`). It typically contains a single machine, for the controller (the `controller` application). If controller {ref}`high availability <high-availability>` is enabled, then the controller model would contain multiple instances. The `controller` model may also contain certain applications which it makes sense to deploy near the controller -- e.g., starting with Juju `3.0`, the `juju-dashboard` application.

2. **Regular model.** This is your Juju workload model. A Juju deployment may have many different workload models, which you create manually (`juju add-model`). It is the model where you typically deploy your applications.

## Model configuration

A model configuration is a rule or a set of rules that define the behavior of a model -- including the `controller` model.

```{ibnote}
See more: {ref}`list-of-model-configuration-keys`,  {ref}`configure-a-model`
```

(model-secret-backend-summary)=
## Model secret backend summary

Detailed model information includes the model's built-in {ref}`secret backend <secret-backend-built-ins>` and the external registrations referenced by its secrets. A user with at least model {ref}`write <user-access-model-write>` access can see this section; a read-only viewer cannot. An absent entry does not mean the backend is unavailable. The summary is neither the {ref}`model's selected backend <secret-backend-check-selection>` nor the {ref}`controller inventory <secret-backend-inspection>`; do not use its `num-secrets` field to decide when to remove a registration.

(choosing-a-credential-for-a-new-model)=
## Choosing a credential for a new model

```{ibnote}
See also: {ref}`Juju CLI | Add a model <add-a-model>`, [Terraform Provider for Juju | Add a credential to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#add-a-credential-to-a-model)
```

When a client omits the credential identifier, the controller looks for the signed-in user's sole {ref}`valid <credential-validity>`, non-revoked credential on the target cloud. With no unique match, the controller can create the model without a credential if the cloud supports empty authentication.

**Who can do this:** A user with at least {ref}`cloud add-model access <user-access-cloud-add-model>` on the target cloud or a {ref}`controller superuser <user-access-controller-superuser>`.

**Errors:** Model creation can fail with these errors:

- *Error message:* `permission denied`. *Trigger:* The caller lacks access to add a model on the target cloud. *What to do:* Ask for cloud `add-model` access.
- *Error message:* `cloud credential for new model is not valid` (or `opening provider for new model ...` if provider preflight fails first). *Trigger:* The cloud requires authentication and the controller found no unique credential, or the supplied credential is invalid. *What to do:* Supply a valid credential identifier for the target cloud.

(changing-a-models-credential)=
## Changing a model's credential

```{ibnote}
See also: {ref}`Juju CLI | Change the credential a model uses <change-the-credential-a-model-uses>`, [Terraform Provider for Juju | Add a credential to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#add-a-credential-to-a-model)
```

Changing a model's credential binds that model to another credential on the same cloud. {ref}`Updating a credential's material <updating-a-credential>` changes what all models bound to that credential use.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` on this model or a {ref}`controller superuser <user-access-controller-superuser>`.

**Errors:** The controller can refuse a model credential change with these errors:

- *Error message:* `the operation has been blocked` or the configured block message. *Trigger:* A change block is active. The controller checks the block before model access. *What to do:* Have the change block lifted before retrying.
- *Error message:* `permission denied`. *Trigger:* The caller lacks access to make the switch. *What to do:* Ask a model admin or controller superuser to switch the model.
- *Error message:* contains `has different cloud to credential`. *Trigger:* The replacement belongs to another cloud. *What to do:* Choose a credential for the model's cloud.
- *Error message:* contains `not found` and `cloud credential`. *Trigger:* The replacement is absent from the controller. *What to do:* Check its cloud, owner and name.
