---
myst:
  html_meta:
    description: "How Juju identifies users, grants access to individual resources, and creates, activates, disables, and removes controller accounts."
---

(user)=
# User

```{ibnote}
See also: {ref}`Juju CLI | Manage users <manage-users>`; {ref}`Juju CLI | Log in <command-juju-login>`; {ref}`Juju CLI | Log out <command-juju-logout>`; {ref}`Terraform Provider for Juju | Manage users <tfjuju:manage-users>`
```

```{ggarch}
:file: ../juju.ggarch
:view: user-account
:caption: A user belongs to a controller. The account saved on a client identifies which user it signs in as on that controller.
:alt: A client contains a saved account that refers to a user inside a controller.
```

In Juju, a **user** is an identity that a {ref}`controller <controller>` keeps in its own directory. A {ref}`client <client>` never holds that identity itself: it only keeps a locally saved account that names which user it signs in as on that controller. Signing out only discards that local account; the user itself stays in the directory until {ref}`removal <removing-a-user>`, which cannot be undone.

(user-names)=
## User names

A username identifies one user on a particular controller. Juju gives the user a unique identifier of its own; an optional display name, such as `Alex Morgan`, is for people reading the user directory, while lookups and grants use the username.

A local username has no domain. Juju drops an explicit `@local` suffix, so `alex@local` and `alex` name the same local user. An external username includes its identity domain, as in `alex@example.com`. The username and any domain must each contain at least two characters and start and end with an ASCII letter or digit. Inside either part, Juju also accepts `.`, `+` and `-`.

(types-of-users)=
## Types of users

- **Local user**: The controller authenticates this user with Juju sign-in details. Bootstrapping a {ref}`controller <controller>` creates the local user `admin` and grants it {ref}`controller superuser access <user-access-controller-superuser>` on that controller. Bootstrap also creates `juju-metrics` with controller login access. An administrator can {ref}`add other local users <adding-a-local-user>`.
- **External user**: An identity provider authenticates this user. When the controller accepts an external user's first sign-in, it records that identity if it doesn't already have a record. An administrator can also establish the record by {ref}`granting access to a named external user <users-eligible-for-an-access-grant>`. The provider manages the user's sign-in details.

A user's sign-in details identify the user to Juju, distinct from the {ref}`cloud credential <credential>` Juju uses to act on a cloud on behalf of a model.

(user-access-levels)=
## User access levels

```{ibnote}
See also: {ref}`Juju CLI | Manage user access <manage-user-access>`; [Terraform Provider for Juju | Manage user access](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-users/#manage-user-access)
```

```{ggarch}
:file: ../juju.ggarch
:view: user-grants
:caption: A user's access level applies to the resource named in the grant. The same user can administer one model and read another.
:alt: One user has two separate grants, admin on one model and read on another.
```

A **grant** assigns an access level to one user on one target: a controller, a cloud on that controller, a model or an application offer. Each target has its own levels.

(users-eligible-for-an-access-grant)=
### Users eligible for an access grant

A local user must already exist on the controller. For a controller, cloud or model, a successful grant to a new external username creates a Juju user record for that name. The identity provider manages the external identity. {ref}`Offer grants <changing-access-to-an-offer>` require an enabled user record on the offering controller.

(shared-access-for-external-users)=
### Shared access for external users

`everyone@external` is a special recipient for grants to external users. When Juju checks grants stored on the controller, it uses the higher of the external user's individual level and the level assigned to `everyone@external` **on the same target**. The shared level can apply before the individual user has a record. Local users don't inherit it, and a disabled or removed external user doesn't regain access through it.

For example, suppose an enabled external user has a direct `write` grant on a model and `everyone@external` has `read` on that model. The user's effective level is `write`. If the administrator removes the user's direct grant, the user still has `read`. Changing the shared grant affects other external users too.

(changes-to-a-users-access-grant)=
### Changes to a user's access grant

Granting a higher level raises the direct grant. Granting a level the user already holds or exceeds leaves the grant unchanged.

Revocation sets an existing direct grant to the level immediately below the revoked level, even if the user currently holds a lower level; revoking the lowest level removes the direct grant. Either a grant or a revocation across multiple targets updates each target independently. Model and offer revocations are subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>` and {ref}`offer relation suspension <changing-access-to-an-offer>`.

(valid-access-levels-for-controllers)=
### Valid access levels for controllers

The {ref}`controller access levels <controller-access-levels>` govern access to one controller, including sign-in to its controller and model endpoints.

(user-access-controller-login)=
#### `login`

A user with `login` may sign in to the controller and read the port and public host key for its SSH jump server. That information alone does not authorize a target SSH session. The user must be a {ref}`model admin <user-access-model-admin>` on the destination model or a {ref}`controller superuser <user-access-controller-superuser>`, and present a key registered for that user on that model.

(user-access-controller-superuser)=
#### `superuser`

A controller superuser can administer this controller, including {ref}`adding users <adding-a-local-user>` and {ref}`changing controller access <changing-controller-access>`.

(valid-access-levels-for-clouds)=
### Valid access levels for clouds

The {ref}`cloud access levels <cloud-access-levels>` apply to the named cloud as registered on this controller; the cloud's creator receives admin automatically.

(user-access-cloud-add-model)=
#### `add-model`

The user may create a {ref}`model <model>` on this {ref}`cloud <cloud>`. The grant supplies permission, not a {ref}`cloud credential <credential>` or authority to grant access on an existing model.

(user-access-cloud-admin)=
#### `admin`

The user may do anything possible at this level on the cloud, including {ref}`changing other users' access to it <changing-cloud-access>` and removing it.

(valid-access-levels-for-models)=
### Valid access levels for models

The {ref}`model access levels <model-access-levels>` apply to the named model; its creator receives admin automatically.

(user-access-model-read)=
#### `read`

The user may view the {ref}`model's <model>` {ref}`status <status>`. This level also meets the access requirement for requesting the {ref}`model user list <listing-users-with-model-access>`; the list applies separate rules to determine whose entries the caller can see.

(user-access-model-write)=
#### `write`

The user may change workloads in this model, for example by adding {ref}`units <unit>` to an {ref}`application <application>`.

(user-access-model-admin)=
#### `admin`

The user may do anything possible at this level on the model, including {ref}`changing other users' access to it <changing-model-access>` and authorizing SSH access to its {ref}`machines <machine>`.

(valid-access-levels-for-application-offers)=
### Valid access levels for application offers

The {ref}`offer access levels <offer-access>` apply to one offer in the model that publishes it.

(user-access-offer-read)=
#### `read`

The user may {ref}`find <finding-offers>` and {ref}`view <viewing-an-offer>` the offer.

(user-access-offer-consume)=
#### `consume`

The user may also obtain the offering controller's details to {ref}`consume the offer <consuming-an-offer>`. Adding the offered application to the consuming model also requires at least {ref}`model write access <user-access-model-write>` on that model.

(user-access-offer-admin)=
#### `admin`

The user may also {ref}`change other users' access to this offer <changing-access-to-an-offer>`.

(adding-a-local-user)=
## Adding a local user

```{ibnote}
See also: {ref}`Juju CLI | Add a user <add-a-user>`; [Terraform Provider for Juju | Add a user](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-users/#add-a-user)
```

Adding a local user registers it on the controller with {ref}`controller login access <user-access-controller-login>`, under a valid local {ref}`username <user-names>` (not an external username) that must not already belong to an active or disabled user on the controller. The administrator sets this user's password directly or leaves it to the new user, in which case the controller returns an activation key for an invitation; neither form grants access to a model.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.

(activating-a-local-user)=
## Activating a local user

```{ibnote}
See also: {ref}`Juju CLI | Activate a local user <activate-a-local-user>`
```

```{ggarch}
:file: ../juju.ggarch
:view: user-registration
:caption: A local user invitation lets its recipient choose a password. The administrator passes the invitation privately; the controller accepts the password before the recipient's client saves the account.
:alt: An administrator hands an invitation to the user. The user chooses a password, the controller consumes the activation key, and the user's client saves the account.
```

Activation lets the invited user set a password on the controller for an enabled account using a current, matching one-use activation key. The controller consumes that key when it accepts the recipient's password, even if saving the account on the client fails later. The controller refuses activation if no current key exists, the data does not match the latest invitation, or the account is disabled.

**Who can do this:** The recipient of a valid invitation for that local user.

(listing-users-on-a-controller)=
## Listing users on a controller

```{ibnote}
See also: {ref}`Juju CLI | List users on a controller <list-users-on-a-controller>`
```

A {ref}`controller superuser <user-access-controller-superuser>` receives the directory of enabled users and can include disabled users on request. Other callers see their own record; {ref}`listing users with model access <listing-users-with-model-access>` covers model grants separately.

**Who can do this:** Any signed-in user. The caller's controller access determines which records the controller returns.

(looking-up-a-controller-user)=
## Looking up a controller user

```{ibnote}
See also: {ref}`Juju CLI | View details about a user <view-details-about-a-user>`
```

Looking up a known username returns its record even if the user is disabled; a removed user no longer has a visible record. The controller reports the username, display name, creator, creation time, disabled status and controller access. A disabled record has no current controller access. The last-connection time, when available, is the latest recorded connection to a model on this controller; a model-specific read reports the time for that model.

**Who can do this:** A signed-in user for their own record; a {ref}`controller superuser <user-access-controller-superuser>` for another user.

(changing-a-local-users-password)=
## Changing a local user's password

```{ibnote}
See also: {ref}`Juju CLI | Change a local user's password <change-a-local-users-password>`; [Terraform Provider for Juju | Change a user's password](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-users/#manage-a-user-s-login-details)
```

Changing a password sets the chosen password for an enabled local user. The new password must contain a non-whitespace character and be at most 1,024 bytes. Setting it invalidates any outstanding activation key for that user.

**Who can do this:** The user changing their own password, or a {ref}`controller superuser <user-access-controller-superuser>` setting one for another local user.

(resetting-a-local-users-password)=
## Resetting a local user's password

```{ibnote}
See also: {ref}`Juju CLI | Reset another local user's password <reset-another-local-users-password>`
```

Resetting a local user's password discards the current password and replaces any outstanding activation key. The controller returns a new key so the administrator can invite the user to choose a password again.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>` acting for a different, enabled local user.

(disabling-and-re-enabling-a-user)=
## Disabling and re-enabling a user

```{ibnote}
See also: {ref}`Juju CLI | Disable a user <disable-a-user>`; {ref}`Juju CLI | Re-enable a user <re-enable-a-user>`
```

Disabling an existing user stops new sign-ins to this controller, including those using an unexpired login token, without closing connections already open. The controller preserves the user and its grants (omitting them from active grant listings while disabled); re-enabling the user allows sign-in again with the grants that remain, whereas a removed user cannot be re-enabled. Disabling a user is subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>`.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.

(removing-a-user)=
## Removing a user

```{ibnote}
See also: {ref}`Juju CLI | Remove a user <remove-a-user>`; [Terraform Provider for Juju | Remove a user](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-users/#remove-a-user)
```

Removal permanently retires an existing user's identity on this controller, subject to the {ref}`model administrator requirement <keeping-an-active-model-administrator>`. The built-in controller owner `admin` cannot be removed. The controller clears the user's sign-in material, direct grants and registered {ref}`SSH keys <ssh-key>`, including their model associations. Removal neither revokes cloud credentials nor switches models to replacements; any credential handover must happen before removing the user. Adding the same username later creates a new identity without the old grants or keys.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.
