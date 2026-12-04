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

The controller identifies a model by its UUID. A qualified name pairs a user qualifier with a short name, as in `alice/payments`. Unlike Juju 3.6, Juju 4.1 stores a name qualifier rather than a model owner. On the same controller, `alice/payments` and `bob/payments` can coexist. An activated model already using `alice/payments` prevents creating another with that qualified name. If the matching record is unactivated, Juju attempts to clean it up before creating the new model; creation stops if cleanup fails. The qualifier does not confer {ref}`model access <model-access-levels>`.

(model-taxonomy)=
(model-types)=
## Kinds of models

```{ggarch}
:file: ../juju.ggarch
:view: The controller application in its model
:caption: The controller model hosts the controller application, whose units run the Juju controller.
:alt: The dotted Controller model box contains a box labeled “controller application”.
```

The controller model hosts the `controller` application and can also host separately deployed applications, such as the {ref}`Juju Dashboard <juju-dashboard>`. On machine clouds, a {ref}`high-availability deployment <high-availability>` runs multiple units of the `controller` application in this model.

During bootstrap, Juju starts the controller on the chosen cloud. The controller agent creates the controller model as it initializes. Workload models, by contrast, are created on an already-running controller. The “Under the hood” section of {ref}`Juju architecture <juju-architecture>` shows the bootstrap paths for machines and Kubernetes.

Each model is associated with one cloud. A model's role is separate from the {ref}`kind of cloud <cloud-types>` it uses: a machine model uses machines, and a Kubernetes model uses Kubernetes resources. A workload model can use a cloud different from the controller model's cloud.

(creating-a-model)=
## Creating a model

```{ibnote}
See also: {ref}`Juju CLI | Add a model <add-a-model>`, [Terraform Provider for Juju | Add a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#add-a-model)
```

When a create request reaches the controller without a {ref}`cloud <cloud>`, the controller uses the controller model's cloud. If the region is unspecified on that same cloud, the controller uses the controller model's region. On a different cloud, the controller leaves an unspecified region unset at creation.

The authenticated creator receives {ref}`model admin access <user-access-model-admin>`. A {ref}`controller superuser <user-access-controller-superuser>` can choose another user's qualifier. That choice does not give the named user access; {ref}`grant access separately <changing-model-access>`.

A client can provide {ref}`initial model configuration <model-configuration-precedence>`. The controller handles the requested agent version separately. It defaults to the controller's version and cannot be higher; accepting a lower version does not guarantee a usable binary for provisioning. Workload-model creation does not persist `authorized-keys` from initial model settings. Add {ref}`SSH keys <ssh-key>` to the created model separately.

If creation fails after the controller registers or activates the model, the earlier state can remain. Check whether the qualified name is already present before retrying.

**Who can do this:** A user with at least {ref}`cloud add-model access <user-access-cloud-add-model>` on the selected cloud, or a {ref}`controller superuser <user-access-controller-superuser>`.

(choosing-a-credential-for-a-new-model)=
## Choosing a credential for a new model

```{ibnote}
See also: {ref}`Juju CLI | Add a model <add-a-model>`, [Terraform Provider for Juju | Add a credential to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#add-a-credential-to-a-model)
```

A model that authenticates to its cloud uses a stored {ref}`controller credential <model-credentials>` for that cloud. When the create request reaches the controller without a credential identifier, the controller looks for exactly one {ref}`valid <credential-validity>`, non-revoked credential belonging to the signed-in user for the selected cloud. Without a unique match, the controller can create the model without a credential if the cloud supports empty authentication. Otherwise the client must specify a credential for the target cloud.

**Who can do this:** A user with at least {ref}`cloud add-model access <user-access-cloud-add-model>` on the target cloud or a {ref}`controller superuser <user-access-controller-superuser>`.

(listing-models)=
## Listing models

```{ibnote}
See also: {ref}`Juju CLI | List models on a controller <list-models-on-a-controller>`
```

A user-scoped list returns the models on which that user has a direct grant, with the user's access and last recorded connection for each model. A model accessible only through a {ref}`shared grant <shared-access-for-external-users>` need not appear.

A controller-wide list includes the controller model and the workload models. It is not scoped to a user and does not report any user's access or last connection.

**Who can do this:** A signed-in user can request their own list. A {ref}`controller superuser <user-access-controller-superuser>` can request any user's list or the controller-wide list.

(viewing-a-model)=
## Viewing a model

```{ibnote}
See also: {ref}`Juju CLI | View details about a model <view-details-about-a-model>`, [Terraform Provider for Juju | Reference an externally managed model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#reference-an-externally-managed-model)
```

Model details identify the model by its qualified name and UUID and report its cloud, region and credential association. The user information in the result is separate from {ref}`the model's grant roster <listing-users-with-model-access>`. For a caller who is not a controller superuser, assembling the details requires the caller's own direct model grant. A caller admitted through shared access can therefore be unable to retrieve details.

Callers with at least {ref}`model write access <user-access-model-write>` or {ref}`controller superuser access <user-access-controller-superuser>` can receive additional machine and {ref}`secret backend details <model-secret-backend-summary>`. An omitted field does not establish that the model has no corresponding resources.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` or {ref}`controller superuser access <user-access-controller-superuser>`, subject to the detail requirements above.

(model-access-levels)=
## Model access levels

On a particular model, {ref}`model read access <user-access-model-read>` permits inspecting model status; {ref}`model write access <user-access-model-write>` also permits workload changes such as adding units. A {ref}`model admin <user-access-model-admin>` can also share the model. A {ref}`controller superuser <user-access-controller-superuser>` can administer it without an explicit model grant.

The {ref}`model creation rules <creating-a-model>` distinguish the creator's grant from the qualifier in the model's name.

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
See also: {ref}`Juju CLI | Change a user's model access <change-a-users-model-access>`, [Terraform Provider for Juju | Manage access to a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#for-a-regular-juju-controller)
```

Changing the grant updates the user's direct access to this model, not the model's qualifier. An external user can retain {ref}`shared access on the same model <shared-access-for-external-users>` after their direct grant is removed. Revocation is subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>`.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` on this model or a {ref}`controller superuser <user-access-controller-superuser>`.

(keeping-an-active-model-administrator)=
### Keeping an active model administrator

Before removing or disabling a user, the controller checks that every model has another enabled user with an explicit {ref}`model admin grant <user-access-model-admin>`. Before revoking model access, the controller makes that check on the affected model. To count towards the check, a controller superuser must hold an explicit model admin grant.

(model-configuration-precedence)=
## Model configuration

```{ggarch}
:file: ../juju.ggarch
:view: New model setting precedence
:caption: A new model uses the explicit setting of 30 minutes for its status update interval, ahead of the regional and cloud-wide defaults.
:alt: For update-status-hook-interval, the model's 30-minute setting takes precedence over the region's 15-minute default, which takes precedence over the cloud's 5-minute default.
```

For ordinary settings at creation, an explicit model setting takes precedence over a regional default, then a cloud-wide default, then a provider default, then a built-in default. Juju stores the resulting values. Changing a default does not rewrite a setting in an existing model.

(reading-model-configuration)=
## Reading model configuration

```{ibnote}
See also: {ref}`Juju CLI | Configure a model <configure-a-model>`
```

Reading model configuration returns the settings of that model, including the controller model when it is the target. For available settings, their types and defaults, use the {ref}`model configuration key list <list-of-model-configuration-keys>`. Juju hides settings marked secret from callers who are neither model admins nor controller superusers.

A source label describes where the returned value matches a current default. Juju compares it with the built-in or provider value first, then the cloud-wide and regional defaults. If it matches none of them, the source is the model. A value explicitly set on the model can still match a default, so the label does not record how the model acquired it.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` or {ref}`controller superuser access <user-access-controller-superuser>`.

(changing-model-configuration)=
## Changing model configuration

```{ibnote}
See also: {ref}`Juju CLI | Configure a model <configure-a-model>`, [Terraform Provider for Juju | Configure a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#configure-a-model)
```

Changing configuration on an existing model affects that model. Juju checks restricted keys, known value types and setting-specific rules. A successful reset of an ordinary setting replaces its stored value with the current applicable default, or clears it if there is no default. That can differ from the value the model received at creation.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>` on the target model, when changes are enabled. Setting a key marked secret also requires {ref}`model admin access <user-access-model-admin>` or {ref}`controller superuser access <user-access-controller-superuser>`.

(managing-model-defaults)=
## Managing model defaults

```{ibnote}
See also: {ref}`Juju CLI | Set model defaults <set-model-defaults>`
```

The controller keeps model defaults by cloud. A region can override its cloud-wide value for a setting. Removing a regional override exposes the cloud-wide or lower-priority default for new models in that region. To change an existing model, edit its settings or {ref}`reset them against the current defaults <changing-model-configuration>`.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`. A change block on the controller model prevents setting or removing defaults.

(changing-a-models-credential)=
## Changing a model's credential

```{ibnote}
See also: {ref}`Juju CLI | Change the credential a model uses <change-the-credential-a-model-uses>`
```

Changing a model's credential binds that model to a stored {ref}`controller credential <model-credentials>` on the same cloud. The controller checks for a change block before checking model access. The change replaces this model's reference, not the credential material; other models keep their bindings. {ref}`Updating the credential's material <updating-a-credential>` instead changes what all models bound to that record use.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` on the target model or a {ref}`controller superuser <user-access-controller-superuser>`, when model changes are enabled.

(model-secret-backend-summary)=
## Model secret backend summary

Detailed model information includes the model's built-in {ref}`secret backend <secret-backend-built-ins>` and the external registrations referenced by its secrets. A user with at least model {ref}`write <user-access-model-write>` access can see this section; a read-only viewer cannot. An absent entry does not mean the backend is unavailable. The summary is neither the {ref}`model's selected backend <secret-backend-check-selection>` nor the {ref}`controller inventory <secret-backend-inspection>`; do not use its `num-secrets` field to decide when to remove a registration.

(destroying-a-model)=
## Destroying a model

```{ibnote}
See also: {ref}`Juju CLI | Destroy a model <destroy-a-model>`, [Terraform Provider for Juju | Destroy a model](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-models/#destroy-a-model)
```

Destroying a workload model schedules removal of the model and its applications and resources. Acceptance is not confirmation that removal is complete. The controller model is ordinarily removed by destroying its {ref}`controller <controller>`.

If the target model has persistent storage, choose whether to destroy the backing or release it from Juju without destroying it. This choice also applies to unattached model-scoped backing. Forcing removal does not make the choice or bypass command restrictions. If the controller refuses a request without a storage choice, check the model before retrying: the controller can already have marked it as dying.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` on the target model or a {ref}`controller superuser <user-access-controller-superuser>`, when the model allows destruction, removal and changes.
