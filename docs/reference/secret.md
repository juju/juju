---
myst:
  html_meta:
    description: "Juju secret reference: ownership, access grants, revision tracking, rotation, expiry, and removal for user and charm secrets."
---

(secret)=
# Secret

```{ibnote}
See also: {ref}`Juju CLI | Manage secrets <manage-secrets>`, [Terraform Provider for Juju | Manage secrets](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-secrets/), [Ops | Manage secrets](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/)
```

```{ggarch}
:file: ../juju.ggarch
:view: secret-overview
:caption: A secret's owner can let an application read its values without giving up ownership. In this example, the model owns the user secret and the reporting application has a read grant.
:alt: The model owns a user secret, and the secret is granted to the reporting application for reading.
```

In Juju, a secret is a set of named values, such as a username and password, that Juju stores together. The secret's {ref}`URI <secret-uri>` identifies it; a {ref}`grant <granting-access-to-a-secret>` lets a recipient read its values.

A {ref}`model <model>` owns a {ref}`user secret <user-secret>` that an operator creates. A {ref}`charm <charm>` creates an {ref}`application secret <application-secret>` when its {ref}`application <application>` needs a secret that stays with it as leaders change, or a {ref}`unit secret <unit-secret>` when a particular {ref}`unit <unit>` needs its own secret.

(secret-taxonomy)=
(secret-ownership)=
## Secret ownership

(user-secret)=
### User secret

A user secret belongs to the model where the operator creates it. Another operator with the required model access can manage the same secret. A user secret's application grants apply within that model.

(charm-secret)=
### Charm secret

A charm secret belongs to an application or unit. That owner can keep it for its own use or grant access through a {ref}`relation <relation>`.

(application-secret)=
#### Application secret

An application secret remains with the application when leadership changes. The current leader manages it; the application's other units can read it.

(unit-secret)=
#### Unit secret

A unit secret belongs to one unit, which can manage it without being the leader. Other units need a grant. Juju {ref}`removes the unit's secrets <removing-unit-owned-secrets>` when it deletes the owning unit. Removing the owning application removes its application secrets.

(secret-identification)=
(secret-identifiers)=
## Secret identifiers

(secret-uri)=
### Secret URI

Juju assigns a secret URI when it creates a secret. The URI identifies the secret across revisions and name changes. Use the complete URI to refer to a secret across models: its source model tells Juju where to fetch the content.

(secret-name)=
### Secret name

A user secret can have a name chosen by the operator. Juju rejects a nonempty name already used by another user secret in that model. A name is separate from the keys in the secret's content.

(secret-label)=
### Secret label

A charm can label a secret it owns. A label on a unit secret must differ from the labels on that unit's other secrets and its application's secrets. A label on an application secret must also differ from the labels on secrets owned by any of its units. Different units can reuse a label if it does not conflict with an application label.

When a unit reads a secret granted to it by another owner, it can supply the URI and its own label, then use that label for later reads. To look up an application secret by label, units of the owning application use the owner's label, not a separate consumer label. An owner that supplies a new label when reading an existing owned secret by URI can rename it immediately, without waiting for hook commit.

(where-a-secret-s-value-is-stored)=
(secret-size)=
(secret-content-and-storage)=
## Secret content and storage

A secret revision holds the complete set of values at one point in time. Juju stores a revision's values through the model's {ref}`secret backend <secret-backend>`. The store holding the revision determines whether its values are {ref}`encrypted at rest <secret-backend-encryption-at-rest>`.

(secret-lifecycle)=
(user-secret-lifecycle)=
(charm-secret-lifecycle)=
(creating-a-secret)=
## Creating a secret

```{ibnote}
See also: {ref}`Juju CLI | Add a secret <add-a-secret>`, [Terraform Provider for Juju | Add a secret](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-secrets/#add-a-secret), [Ops | Add a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#add-and-grant-access-to-a-secret)
```

Creating a secret requires content. Juju returns its URI and uses revision 1 for the initial content. An application or unit can also give its secret a {ref}`label <secret-label>`.

A charm can read back a secret it creates in a hook before Juju commits the new secret. For the charm's staged create, update and grant operations, the controller records metadata and grants at hook commit. An external store can receive content writes or deletions before that commit, so failure to commit does not establish that the store is unchanged.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can create a user secret. A unit can create its own secret; the leader can create a secret for its application.

(listing-secrets-by-owner)=
(listing-secrets)=
## Listing secrets

```{ibnote}
See also: {ref}`Juju CLI | View all the available secrets <view-all-the-available-secrets>`, {ref}`Juju CLI | List secrets owned by a unit <list-secrets-owned-by-a-unit>`
```

Listing secrets returns metadata for user and charm secrets in a model. Filtering by owner returns charm secrets belonging to the specified application or unit. A unit-owner query excludes application-owned secrets and secrets merely granted to the unit.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` to the model. A unit can list the secrets it owns, and the leader can also list the application's secrets. A grant to read another secret does not add it to the unit's own inventory.

(inspecting-a-secret)=
## Inspecting a secret

```{ibnote}
See also: {ref}`Juju CLI | View details about a secret <view-details-about-a-secret>`
```

Inspecting a secret can return its ownership, grants and revision metadata without revealing its contents. An operator can select a secret by URI or look up a name or label. Labels can match more than one owner's secret; use the URI to identify exactly one.

An operator who requests the contents gets the latest revision by default and can request a particular revision instead. Use the URI when checking whether a specific revision exists: an exact lookup rejects a missing revision, while a label lookup can still match the secret.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` can inspect metadata. A {ref}`model admin <model-admin-access>` or {ref}`controller superuser <controller-superuser-access>` can also request content. A unit can inspect the metadata of secrets it owns; the leader can also inspect application-owned secrets.

(revision-backend)=
(secret-revision-backend)=
### Secret revision backend

```{ibnote}
See also: {ref}`Juju CLI | Check which backend holds a revision <check-secret-backend-movement>`
```

The revision's `backend` field identifies its recorded location. `internal` means Juju holds the value; `<model>-local` identifies the model's built-in Kubernetes store. A named external backend appears under its registration name, or as `<unknown>` if Juju cannot resolve the registration. This metadata describes the revision, not the model's {ref}`active backend <secret-backend-active>` or whether a stored value is still readable.

(permissions-around-secrets)=
(relation-granted-secret-access)=
(granting-access-to-a-secret)=
## Granting access to a secret

```{ibnote}
See also: {ref}`Juju CLI | Grant access to a secret <grant-access-to-a-secret>`, [Terraform Provider for Juju | Manage access to a secret](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-secrets/#manage-access-to-a-secret), [Ops | Grant access to a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#add-and-grant-access-to-a-secret)
```

A grant lets an application or unit read a secret without taking ownership of it. The recipient still needs a reference. A charm with a secret-valued configuration option receives a URI, not the value. Setting the option does not grant access or establish that the secret is readable. For a charm secret shared through a relation, the owner can pass the URI in the {ref}`relation settings <relation-settings>`.

The grant's scope depends on the kind of secret:

- A user secret grant covers an application in the same model, including its units.
- A charm secret grant is scoped to a relation. Within one model the owner can grant access to the related application or to a unit in it. Across models, the grant goes from the offering side to the consuming application. An application grant already covers its units; revoke the narrower unit grants on that relation before broadening them to an application grant.

A cross-model read requires an active connection on the relation that grants access. {ref}`Suspension <suspending-and-resuming-a-relation>` prevents reads through that connection; resuming it lets the consumer read again if the grant remains. {ref}`Deleting the relation <data-removed-with-a-relation>` removes its grants, not the secret. When an external backend holds the revision, the consuming unit also needs to reach the store.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can grant access to a user secret. For a charm secret, the owning unit or the owning application's leader can grant access.

(updating-a-secret)=
## Updating a secret

```{ibnote}
See also: {ref}`Juju CLI | Update a secret <update-a-secret>`, [Terraform Provider for Juju | Update a secret](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-secrets/#update-a-secret), [Ops | Create a new secret revision](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#create-a-new-secret-revision)
```

Updating a secret with changed content creates a revision of the same secret. The new revision contains the full set of values supplied in the update; keys left out of the update are absent from that revision. Updating metadata alone or supplying unchanged content does not add a revision.

An updating charm can read pending changed content by peeking or refreshing in the same hook. The controller records the revision when the hook's changes commit.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can update a user secret. For a charm secret, the owning unit or the owning application's leader can update it.

(revoking-access-to-a-secret)=
## Revoking access to a secret

```{ibnote}
See also: {ref}`Juju CLI | Revoke access to a secret <revoke-access-to-a-secret>`, [Ops | Revoke a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#revoke-a-secret)
```

Revoking access withdraws the grant to the selected application or unit. For a charm secret, a relation can identify the application, but does not restrict revocation to that relation. Revoking a grant to one unit does not withdraw a grant to its application. Revocation does not erase the secret or reset a unit's tracked revision. If access is restored and the revision still exists, the unit can read that revision again.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can revoke a user secret grant. For a charm secret, the owning unit or the owning application's leader can revoke a grant.

(reading-a-secret-revision)=
## Reading a secret revision

```{ibnote}
See also: [Ops | Start tracking a different secret revision](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#start-tracking-a-different-secret-revision), [Ops | Peek at a new secret revision](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#peek-at-a-new-secret-revision)
```

```{ggarch}
:file: ../juju.ggarch
:view: secret-revisions
:caption: Units can track different revisions of the same secret. Revision 2 is the latest; reporting/0 still reads revision 1 while reporting/1 has refreshed to revision 2.
:alt: Two units read the same secret. The unit reporting/0 tracks revision 1, and reporting/1 tracks the latest revision, revision 2.
```

The first time a unit reads committed content, it starts tracking the latest revision, even if it peeks on that read. Reading a newly created secret in the same hook before it commits returns its staged value without starting to track it. Later ordinary reads use the unit's tracked revision. A unit can peek at the latest without changing an existing tracked revision, or refresh to make the latest revision the one it reads thereafter. On the first access after its consuming model migrates, Juju can refresh a cross-model secret even when the unit peeks.

**Who can do this:** A unit that owns the secret, belongs to its owning application, or has read access directly or through an application grant.

(secret-change-notifications)=
## Secret change notifications

Juju can notify a unit that has read a secret when the unit agent learns of a newer revision. The {ref}`secret-changed hook <hook-secret-changed>` does not refresh the revision that the unit tracks. A charm can still read its tracked revision or choose to refresh. Across models, do not rely on a separate notification for each published revision or on every unit receiving a notification after a reconnect.

(secret-rotation)=
## Secret rotation

```{ibnote}
See also: [Ops | Change the rotation policy or expiration date of a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#change-the-rotation-policy-or-the-expiration-date-of-a-secret)
```

A charm secret can have a rotation policy: `never` (the default), `hourly`, `daily`, `weekly`, `monthly`, `quarterly` or `yearly`. Juju delivers a {ref}`secret-rotate hook <hook-secret-rotate>` to ask the owner to supply new content. If the owner completes the hook without publishing a new revision, Juju can schedule another attempt.

**Who can do this:** The owning unit or application's leader can configure rotation and supply the replacement values. Juju schedules the hook.

(secret-expiry)=
## Secret expiry

```{ibnote}
See also: [Ops | Change the rotation policy or expiration date of a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#change-the-rotation-policy-or-the-expiration-date-of-a-secret)
```

Expiry is set on a charm secret revision. The {ref}`secret-expired hook <hook-secret-expired>` tells its owner to retire the revision. Reaching the expiry time does not delete the revision or stop reads of it. Juju can deliver the hook again while the revision remains.

Check whether consumers still need the expired revision before {ref}`removing it <removing-a-secret>`. If they need replacement values, {ref}`publish a new revision <updating-a-secret>` and let them {ref}`refresh <reading-a-secret-revision>` first.

**Who can do this:** The owning unit or application's leader can set expiry and retire the revision. Juju schedules the hook.

(obsolete-secret-revisions)=
## Obsolete secret revisions

An older revision is eligible for cleanup once no local or remote unit tracks it. A user secret keeps obsolete revisions by default. Enabling automatic pruning lets Juju delete obsolete revisions, including ones retained before pruning was enabled.

For a charm secret, Juju notifies the owner through the {ref}`secret-remove hook <hook-secret-remove>` that a revision is obsolete. The owner can remove it in response; the notification does not delete it.

(removing-a-secret)=
## Removing a secret

```{ibnote}
See also: {ref}`Juju CLI | Remove a secret <remove-a-secret>`, [Terraform Provider for Juju | Remove a secret](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-secrets/#remove-a-secret), [Ops | Remove a secret](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#remove-a-secret), [Ops | Remove a single secret revision](https://canonical.com/juju/docs/ops/latest/howto/manage-secrets/#remove-a-single-secret-revision)
```

Removing a secret schedules deletion of all its revisions, or of the specified revision. Removing its last revision removes the secret itself. The removal request does not confirm that the values have been deleted from an external store.

Juju can delete a revision that a unit still tracks. The unit's ordinary read then fails. If the secret still has another revision and the unit still has access, refreshing selects the latest remaining revision.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can remove a user secret or revision. For a charm secret, the owning unit or the owning application's leader can remove it.

(removing-unit-owned-secrets)=
## Removing unit-owned secrets

```{ibnote}
See also: {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

When Juju {ref}`deletes the owner unit <deleting-a-unit>`, it removes that unit's secret metadata. It deletes internally stored content; for external backends it attempts content deletion and logs failures. Metadata disappearance therefore does not prove erasure at an external backend. Application-owned secrets do not belong to the retiring unit.

**Who can do this:** The controller.
