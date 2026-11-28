---
myst:
  html_meta:
    description: "Juju secret reference: manage sensitive data like credentials, API keys, and certificates. Learn charm secrets, user secrets, and secret backends."
---

(secret)=
# Secret

```{ibnote}
See also: {ref}`manage-secrets`
```

In Juju, a **secret** is a sensitive bit of information (e.g., account credential, password, certificate, SSH key, API key, encryption key, etc.) that a {ref}`charm <charm>` needs to know.

## Secret taxonomy

(charm-secret)=
### Charm secret

A **charm secret** is a secret created by a charm. Its owner can grant another charm access over a relation and share the secret ID through {ref}`relation settings <relation-settings>`.

(unit-secret)=
#### Unit secret

A **unit secret** is a {ref}`charm secret <charm-secret>` created by a unit and owned by the unit.

(application-secret)=
#### Application secret

An application secret is a {ref}`charm secret <charm-secret>` created on behalf of the application by its leader. The application remains the owner when leadership moves to another unit.

(user-secret)=
### User secret

A **user secret** is a secret created by a {ref}`user <user>` with a {ref}`model admin access level <user-access-model-admin>` and (because this does not have a fixed identity) owned by the model. A user secret is shared with a charm (the secret 'observer') via a configuration option. The charm must support the configuration option.

## Secret identification

Secrets are identified by an automatically assigned URI (see more: {ref}`secret-uri`).

The secret URI can always be used in any content to identify a secret. Additionally, users give secrets they create names (see more: {ref}`secret-name`), and charms may choose to assign labels to secrets (see more: {ref}`secret-label`).

In short, the same secret may end up being associated with multiple identifiers. For example:

- (name vs. URI vs. label:) I as a user might create a secret with a name that makes sense to me, for example, `my-api-key`. Juju assigns it a URI, for example, `9m4e2mr0ui3e8a215n4g`. When I then configure a charm to use it, the charm might give it a label, for example, `vault-api-token`.
- (label vs. URI vs. label:) A leader unit creates an application secret and assigns to it a label in its capacity as the secret owner, for example, `db-password`. Juju assigns it a URI, e.g., `6k7n4ps1vj2d9b318x5w`. Any unit granted permission to the secret (peer units get implicit permission) might assign another label in their capacity as secret consumers, for example, `shared-db-creds`.

(secret-uri)=
### Secret URI

In both {ref}`user secrets <user-secret>` and {ref}`charm secrets <charm-secret>`, a secret URI is automatically assigned by Juju when the secret is added, either by a user through a Juju client or by a charm via `secret-add`. The URI is returned to the caller so they can then use it in subsequent actions (for example, a charm might grant permission to that secret using the URI and then put the URI in relation settings).

(secret-name)=
### Secret name

In {ref}`user secrets <user-secret>`, a secret name is the string identifier assigned to a secret by the user when adding the secret to Juju, for their own reference.

Secret names must start with a lowercase letter, followed by a sequence of letters, numbers, and dashes, and must not end with a dash; in short, they must comply with the following regex: `^([a-z](?:-?[a-z0-9]){2,})$`.

(secret-label)=
### Secret label

In {ref}`user secrets <user-secret>` or {ref}` charm secrets <charm-secret>`, a secret label is a string identifier that may be assigned to a secret by the secret owning and, respectively, the secret consuming charm for their own internal reference.

Unlike secret names, labels have no format constraints and can be any string. This flexibility allows charms to use their own naming conventions for internal reference.

## Secret size

The maximum size for a base64-encoded secret value is `1MB` (1,000,000 bytes) per key. This limit ensures compatibility across all secret backends, including Vault and Kubernetes.

## Where a secret's value is stored

The {ref}`secret backend <secret-backend>` stores a revision's value. The controller registration identifies the store; its {ref}`provider settings <secret-backend-configuration-options>` describe how Juju connects to it.
To find out whether the value is encrypted where it is stored, see {ref}`secret-backend-encryption-at-rest`.

(secret-revision-backend)=
### Revision backend

```{ibnote}
See also: {ref}`Juju CLI | Check which backend holds a revision <check-secret-backend-movement>`
```

The `backend` field of a revision identifies its recorded location, not the model's current selection. `internal` means Juju holds the value; `<model>-local` identifies the model's built-in Kubernetes store. A named external backend appears under its registration name. If Juju can no longer resolve the registration, the field is `<unknown>`. A model reader can inspect revision locations without revealing any values. This metadata does not test whether a remote copy still exists.

(relation-granted-secret-access)=
## Permissions around secrets

An entity -- unit/app or user -- that has created / owns the secret can **manage** it (call `secret-set, secret-grant, secret-revoke, secret-info-get`, etc.).

An entity that does not own the secret can only **view** it (call `secret-get`), and only if it has been granted access to it -- except for peer units or a model admin user, who get view access automatically.

When a {ref}`cross-model relation is suspended <suspending-and-resuming-a-relation>`, a consumer relying on a grant over that relation loses access to the secret. Resuming the connection restores access if the grant remains. An explicit revocation takes that access away; {ref}`deleting the relation <data-removed-with-a-relation>` removes its grants, not the secret.

## Secret lifecycle

### Charm-secret lifecycle

Charms can use relations to share secrets, such as API keys, a database's address, credentials and so on. Like a relation has a "provider" and a "requirer", so a secret has an "owner" and an "observer" -- though these need not coincide with the applications' roles in the relation.

When a charm adds a secret, Juju returns a **secret ID**. The charm can share the ID through relation settings, but the ID does not grant access. To let a remote unit read the secret, grant access to that unit or its application.

Once the remote unit (the secret **observer**) gets its contents for the first time, it starts to track that secret in Juju -- more specifically, its *latest revision*, as we will see later. When the owner adds the secret, and when the observer gets it, they both have a chance to assign to the secret a **label**, a locally-unique string that will be associated with that secret and can be used by the charm to refer to the secret "by name".

The owner can choose at any time to publish a new **revision** of the secret, that is, change its payload (for example, replace an old key with a new one). When that happens, the observer will be notified by means of a `secret-changed` event. The observer can then **refresh** the secret, which means inform Juju that it wishes to start tracking the latest revision. From that moment on, every time the unit gets the secret, it will receive the newly-tracked revision's contents.

However, a unit does not have to immediately update whenever a new revision becomes available. It can **peek** the secret's contents, which means to inspect the latest revision of the secret without updating to it, or choose to do nothing.

```{important}

When a unit gets a secret for the first time it will automatically be set to track the latest revision. A unit cannot choose to track an outdated revision, but it can in principle refuse to update to a newer one.

```

When a charm secret is added, the owner can configure it to have a **rotation** policy (hourly, daily, monthly, and so on). In that case, the owner will be periodically notified, by means of a `secret-rotate` event, that it is time to rotate the secret -- that is, create a new revision for it.

Alternatively, a charm secret can be configured to have an **expiration** date, that is, a specific point in time at which the charm will be notified by Juju that it is time to retire the secret by means of a `secret-expired` event.

Juju maintains a list of which observers are tracking each revision of each secret. The idea is that if an observer receives a `secret-changed` event, it will update the secret and start tracking the latest revision. Once Juju notices that there are no observers left for a given revision, it will notify the secret owner that that secret revision can be safely **removed** -- which corresponds to the `secret-remove` event.

```{important}

Charms that create secrets should _always_ handle the `secret-remove` event. That is because secret revisions, even if obsolete, remain until removed by the charm; if a charm does not remove them, they accumulate indefinitely.

```

### User-secret lifecycle

A user secret's lifecycle consists of:

1. **Create**: A model admin creates the secret.
2. **Grant**: The admin grants access to an application — this does **not** fire a hook on the observing charm.
3. **Configure**: The admin sets the application's configuration option to the secret URI — this triggers a `config-changed` hook on the observing charm.
4. **Update**: The admin updates the secret content — this triggers `secret-changed` on all observing units.

The **only hook** a user-secret observer receives is `secret-changed`. There is no `secret-rotate`, `secret-expired`, or `secret-remove` lifecycle for user secrets.

> See also: {ref}`hook-secret-changed`, {ref}`manage-secrets`, {ref}`Juju CLI | add-secret <command-juju-add-secret>`, {ref}`Juju CLI | grant-secret <command-juju-grant-secret>`, {ref}`Juju CLI | config <command-juju-config>`, {ref}`Juju CLI | update-secret <command-juju-update-secret>`

(listing-secrets-by-owner)=
## Listing secrets by owner

```{ibnote}
See also: {ref}`Juju CLI | List secrets owned by a unit <list-secrets-owned-by-a-unit>`
```

A unit-owner query selects secrets owned by that particular unit. It excludes application-owned secrets and secrets merely granted to the unit. Listing ownership does not require reading the contents.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` to list metadata.

(removing-unit-owned-secrets)=
## Removing unit-owned secrets

```{ibnote}
See also: {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

When Juju {ref}`deletes the owner unit <deleting-a-unit>`, it removes that unit's secret metadata. It deletes internally stored content; for external backends it attempts content deletion and logs failures. Metadata disappearance therefore does not prove erasure at an external backend. Application-owned secrets do not belong to the retiring unit.

**Who can do this:** The controller.
