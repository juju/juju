---
myst:
  html_meta:
    description: "Juju model identity, roles, creation, discovery, access, configuration, cloud credentials, and removal."
---

(model)=
# Model

```{ibnote}
See also: {ref}`Juju CLI | Manage models <manage-models>`, {ref}`Terraform Provider for Juju | Manage models <tfjuju:manage-models>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Workload models under one controller
:caption: A model gives applications and their infrastructure a workspace of their own. Here, one Juju controller manages separate models for the storefront and for monitoring.
:alt: Two “manages” arrows lead from the Juju controller to two dotted model boxes. The Storefront model groups a web app and a database; the Monitoring model contains Prometheus.
```

In Juju, a **model** is a workspace for {ref}`applications <application>` and the infrastructure they use, such as {ref}`machines <machine>` and {ref}`storage <storage>`. Each model has one backing {ref}`cloud <cloud>`. Juju uses that cloud's API to request compute, networking and, where available, storage for the model.

A {ref}`controller <controller>` runs in its controller model, using resources from that model's cloud. It can manage workload models backed by the same cloud or by other clouds registered with it.

(model-names)=
## Model names

A qualified model name pairs a user qualifier with a short name. For example, `alice/my-model` and `bob/my-model` can coexist on the same controller. A fully created model reserves its qualified name.

The controller identifies the model itself by its UUID. The qualifier is part of the name; {ref}`model access <model-access-levels>` comes from grants.

(model-taxonomy)=
(model-types)=
(kinds-of-models)=
## Model roles

```{ggarch}
:file: ../juju.ggarch
:view: The controller application in its model
:caption: The controller model hosts the controller application, whose units run the Juju controller.
:alt: The dotted Controller model box contains a box labeled “controller application”.
```

A Juju controller runs its control plane in a dedicated model called the controller model. The same controller manages workload models, where users deploy their applications. Either role can use a {ref}`machine cloud or a Kubernetes cloud <cloud-types>`.

The controller model hosts the `controller` application and can also host separately deployed applications, such as the {ref}`Juju Dashboard <juju-dashboard>`. On machine clouds, a {ref}`high-availability deployment <high-availability>` runs multiple units of the `controller` application in this model.

Bootstrap creates the controller model along with the controller. Juju creates workload models on an already-running controller.

(creating-a-model)=
## Creating a model

```{ibnote}
See also: {ref}`Juju CLI | Add a model <add-a-model>`, [Terraform Provider for Juju | Add a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#add-a-model)
```

When a create request reaches the controller without a {ref}`cloud <cloud>`, the controller uses the controller model's cloud. If the region is unspecified on that same cloud, the controller uses the controller model's region. On a different cloud, the controller leaves an unspecified region unset at creation.

The authenticated creator receives {ref}`model admin access <model-admin-access>`. A {ref}`controller superuser <controller-superuser-access>` can choose another user's qualifier. That choice does not give the named user access; {ref}`grant access separately <changing-model-access>`.

A client can provide {ref}`initial model configuration <model-configuration-precedence>`. The controller handles the requested agent version separately. It defaults to the controller's version and cannot be higher; accepting a lower version does not guarantee a usable binary for provisioning. Workload-model creation does not persist `authorized-keys` from initial model settings. Add {ref}`SSH keys <ssh-key>` to the created model separately.

If creation fails, check whether the qualified name is already in use before retrying. Juju can reuse an incomplete model's name only if it can clean up the failed attempt.

**Who can do this:** A user with at least {ref}`cloud add-model access <cloud-add-model-access>` on the selected cloud, or a {ref}`controller superuser <controller-superuser-access>`.

(choosing-a-credential-for-a-new-model)=
## Choosing a credential for a new model

```{ibnote}
See also: {ref}`Juju CLI | Add a model <add-a-model>`, [Terraform Provider for Juju | Add a credential to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#add-a-credential-to-a-model)
```

A model that authenticates to its cloud uses a stored {ref}`controller credential <model-credentials>` for that cloud. If a client omits the credential, the controller looks for exactly one {ref}`valid <credential-validity>`, non-revoked credential belonging to the user making the request. Without a unique match, the controller can create the model without a credential if the cloud supports empty authentication. Otherwise the client must specify a credential for the target cloud.

**Who can do this:** A user with at least {ref}`cloud add-model access <cloud-add-model-access>` on the target cloud or a {ref}`controller superuser <controller-superuser-access>`.

(listing-models)=
## Listing models

```{ibnote}
See also: {ref}`Juju CLI | List models on a controller <list-models-on-a-controller>`
```

A list for a specific user shows only models on which that user has a direct grant. For each model it shows the user's access level and last recorded connection. A {ref}`shared grant <shared-access-for-external-users>` alone does not put a model in that user's list.

A controller-wide list shows both the controller model and the workload models. It does not show access levels or last connections for individual users.

**Who can do this:** Users can request their own list. A {ref}`controller superuser <controller-superuser-access>` can request any user's list or the controller-wide list.

(viewing-a-model)=
## Viewing a model

```{ibnote}
See also: {ref}`Juju CLI | View details about a model <view-details-about-a-model>`, [Terraform Provider for Juju | Reference an externally managed model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#reference-an-externally-managed-model)
```

Model details identify the model by its qualified name and UUID and report its cloud, region and credential association. Unless you are a {ref}`controller superuser <controller-superuser-access>`, you need a direct model grant even if you can otherwise read the model through shared access. The separate {ref}`model user list <listing-users-with-model-access>` shows direct grants according to your access.

Callers with at least {ref}`model write access <model-write-access>` or {ref}`controller superuser access <controller-superuser-access>` can receive additional machine and {ref}`secret backend details <model-secret-backend-summary>`. An omitted field does not establish that the model has no corresponding resources.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` or {ref}`controller superuser access <controller-superuser-access>`, subject to the detail requirements above.

(model-access-levels)=
## Model access levels

Model access applies to one model. The three levels, in increasing order, are `read`, `write`, and `admin`. A {ref}`controller superuser <controller-superuser-access>` can administer a model on that controller without an explicit model grant.

Juju grants model admin access to {ref}`the user who creates the model <creating-a-model>`.

(model-read-access)=
### Model `read` access

A user with `read` may view the model's {ref}`status <status>` and {ref}`request the model user list <listing-users-with-model-access>`. The list applies separate rules to decide whose entries the caller can see.

(model-write-access)=
### Model `write` access

A user with `write` may also change workloads in the model, for example by adding {ref}`units <unit>` to an {ref}`application <application>`.

(model-admin-access)=
### Model `admin` access

A model administrator can also {ref}`change other users' model access <changing-model-access>` and authorize SSH access to the model's {ref}`machines <machine>`.

(listing-users-with-model-access)=
### Listing users with model access

```{ibnote}
See also: {ref}`Juju CLI | List users of a model <list-users-of-a-model>`
```

The model user list reports enabled users with direct grants and their last recorded connections to that model. After meeting the model read requirement, a model admin or controller superuser sees all those entries. Other callers can retrieve only their own direct entry. If a caller can request the list through {ref}`shared access <shared-access-for-external-users>` but can see only their own entry and has no direct grant, the lookup reports that the user was not found on the model.

**Who can do this:** A signed-in user with at least {ref}`model read access <model-read-access>` on that model. {ref}`Controller superuser access <controller-superuser-access>` alone does not meet this requirement.

(changing-model-access)=
### Changing model access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's model access <change-a-users-model-access>`, [Terraform Provider for Juju | Manage access to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#for-a-regular-juju-controller)
```

Changing the grant updates the user's direct access to this model, not the model's qualifier. An external user can retain {ref}`shared access on the same model <shared-access-for-external-users>` after their direct grant is removed. Revocation is subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>`.

**Who can do this:** A {ref}`model admin <model-admin-access>` on this model or a {ref}`controller superuser <controller-superuser-access>`.

(keeping-an-active-model-administrator)=
### Keeping an active model administrator

Before removing or disabling a user, the controller checks that every model has another enabled user with an explicit {ref}`model admin grant <model-admin-access>`. Before revoking model access, the controller makes that check on the affected model. To count towards the check, a controller superuser must hold an explicit model admin grant.

(model-configuration-precedence)=
## Model configuration

```{ggarch}
:file: ../juju.ggarch
:view: New model setting precedence
:caption: A new model uses the explicit setting of 30 minutes for its status update interval, ahead of the regional and cloud-wide defaults.
:alt: For update-status-hook-interval, the model's 30-minute setting takes precedence over the region's 15-minute default, which takes precedence over the cloud's 5-minute default.
```

At creation, an explicit model setting takes precedence over a regional default, then a cloud-wide default, then a provider default, then a built-in default. Juju handles `agent-version` separately {ref}`when creating a model <creating-a-model>`. Juju stores the resulting values. Changing a default does not rewrite a setting in an existing model.

(reading-model-configuration)=
## Reading model configuration

```{ibnote}
See also: {ref}`Juju CLI | Configure a model <configure-a-model>`
```

Reading model configuration returns the settings of that model, including the controller model when it is the target. For available settings, their types and defaults, use the {ref}`model configuration key list <list-of-model-configuration-keys>`. Juju hides settings marked secret from callers who are neither model admins nor controller superusers.

A source label tells you which current default the value matches, or identifies the model as the source if none matches. Even an explicitly set value can match a default, so the label does not tell you how the setting was last changed.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` or {ref}`controller superuser access <controller-superuser-access>`.

(changing-model-configuration)=
## Changing model configuration

```{ibnote}
See also: {ref}`Juju CLI | Configure a model <configure-a-model>`, [Terraform Provider for Juju | Configure a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#configure-a-model)
```

You can set or reset a supported configuration key on an existing model. A reset uses the {ref}`default that applies now <model-configuration-precedence>`, which can differ from the value the model received at creation. If no default applies, Juju clears the setting. The controller checks restricted keys, known value types and setting-specific rules.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` on the target model, when changes are enabled. Setting a key marked secret also requires {ref}`model admin access <model-admin-access>` or {ref}`controller superuser access <controller-superuser-access>`.

(managing-model-defaults)=
## Managing model defaults

```{ibnote}
See also: {ref}`Juju CLI | Set model defaults <set-model-defaults>`
```

The controller keeps model defaults by cloud. A region can override its cloud-wide value for a setting. Removing a regional override exposes the cloud-wide or lower-priority default for new models in that region. To change an existing model, edit its settings or {ref}`reset them against the current defaults <changing-model-configuration>`.

**Who can do this:** A {ref}`controller superuser <controller-superuser-access>`. A change block on the controller model prevents setting or removing defaults.

(changing-a-models-credential)=
## Changing a model's credential

```{ibnote}
See also: {ref}`Juju CLI | Change the credential a model uses <change-the-credential-a-model-uses>`
```

Changing a model's credential binds that model to a stored {ref}`controller credential <model-credentials>` on the same cloud. Other models keep their bindings. {ref}`Updating the credential's material <updating-a-credential>` instead changes what all models bound to that credential use.

**Who can do this:** A {ref}`model admin <model-admin-access>` on the target model or a {ref}`controller superuser <controller-superuser-access>`, when model changes are enabled.

(checking-relations-during-model-migration)=
## Checking relations during model migration

```{ibnote}
See also: {ref}`Juju CLI | Migrate a model <migrate-a-model>`
```

Before transfer, the source controller checks whether application units have entered the relations returned by its model relation inventory. When validating the imported model, the destination checks expected members; for container scope it takes the subordinate unit's {ref}`principal affiliation <relation-scope>` into account.

A required unit that has not joined can stop migration. The controller reports the unit name and relation key so the missing membership can be checked in the source model before retrying.

(model-secret-backend-summary)=
## Model secret backend summary

Detailed model information includes the model's built-in {ref}`secret backend <secret-backend-built-ins>` and the external registrations referenced by its secrets. A user with at least model {ref}`write <model-write-access>` access can see this section; a read-only viewer cannot. An absent entry does not mean the backend is unavailable. The summary is neither the {ref}`model's selected backend <secret-backend-check-selection>` nor the {ref}`controller inventory <secret-backend-inspection>`; do not use its `num-secrets` field to decide when to remove a registration.

(destroying-a-model)=
## Destroying a model

```{ibnote}
See also: {ref}`Juju CLI | Destroy a model <destroy-a-model>`, [Terraform Provider for Juju | Destroy a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#destroy-a-model)
```

Destroying a workload model schedules removal of the model and its applications and resources. Acceptance is not confirmation that removal is complete. The controller model is removed as part of tearing down its {ref}`controller <controller>`; destroying a workload model does not tear down the controller.

If the target model has persistent storage, choose whether to destroy the backing or release it from Juju without destroying it. This choice also applies to unattached model-scoped backing. Forcing removal does not make the choice or bypass command restrictions. If the controller refuses a request without a storage choice, check the model before retrying: the controller can already have marked it as dying.

**Who can do this:** A {ref}`model admin <model-admin-access>` on the target model or a {ref}`controller superuser <controller-superuser-access>`, when the model allows destruction, removal and changes.
