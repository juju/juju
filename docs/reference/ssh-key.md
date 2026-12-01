---
myst:
  html_meta:
    description: "Public SSH keys in Juju: model authorization, ownership, and the requirements for adding, importing, listing, and removing keys."
---

(ssh-key)=
# SSH key

```{ibnote}
See also: {ref}`Juju CLI | Manage SSH keys <manage-ssh-keys>`, {ref}`Terraform Provider for Juju | Manage SSH keys <tfjuju:manage-ssh-keys>`
```

```{ggarch}
:file: ../juju.ggarch
:view: SSH key authorizations
:caption: Alice has registered the same laptop key in both models. Removing it from production leaves her staging registration and Ben's production registration unchanged.
:alt: Two models with their registered public keys. Staging lists Alice's laptop key. Production lists Alice's laptop key and Ben's workstation key.
```

In Juju, an **SSH key** is a [public key](https://www.rfc-editor.org/rfc/rfc4252#section-7) that Juju registers for a {ref}`user <user>` in a particular {ref}`model <model>`. For example, when you run {ref}`juju ssh <command-juju-ssh>` with its default settings, your client connects to the {ref}`controller's SSH server <ssh-server-connections>`. Before opening a session, the server checks both that {ref}`your key is registered in the destination model <ssh-key-authorization>` and that {ref}`your user has SSH access to that model <ssh-server-access>`.

(ssh-key-authorization)=
## SSH key authorization

A user can register the same public key in more than one model. Registering it in one model authorizes it only there.

At bootstrap, Juju registers any public keys supplied for the controller model under its `admin` user.

(adding-an-ssh-key)=
## Adding an SSH key

```{ibnote}
See also: {ref}`Juju CLI | Add an SSH key <add-an-ssh-key>`, [Terraform Provider for Juju | Add an SSH key](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#add-an-ssh-key)
```

Adding a key authorizes it for the caller in the selected model, provided the caller's user account exists on the controller and changes are not blocked on the model. Each entry must parse as one public key, must not use the reserved comment `juju-system-key`, and must not repeat a fingerprint already authorized for the caller in this model or earlier in the same request. Juju adds the keys together: if it refuses any entry, it adds none of them.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.

(importing-ssh-keys)=
## Importing SSH keys

```{ibnote}
See also: {ref}`Juju CLI | Import SSH keys <import-an-ssh-key>`, [Terraform Provider for Juju | Add keys from GitHub or Launchpad](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#add-an-ssh-key)
```

An import authorizes public keys fetched from an external account for an existing Juju user in the selected model, provided changes are not blocked on the model. Each source must be a valid URI for a supported importer — GitHub (`gh:<account>`) or Launchpad (`lp:<account>`) — naming an existing account on that service. Every fetched entry must parse as one public key and must not use the reserved comment `juju-system-key`. Juju skips keys already authorized for that user. Later changes to the external account do not update the model.

Juju processes each source separately. A failure at one source does not undo a successful import from another. The {ref}`Juju CLI import command <import-an-ssh-key>` always names the Juju user `admin` as the recipient; to authorize keys for another user, sign in as that user and {ref}`add the public key <add-an-ssh-key>`.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.

(listing-ssh-keys)=
## Listing SSH keys

```{ibnote}
See also: {ref}`Juju CLI | List SSH keys <view-the-available-ssh-keys>`, [Terraform Provider for Juju | Query SSH keys in a model](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-models/#define-what-you-want-to-query-for)
```

The list contains only the caller's keys in the selected model, even when the caller administers the model. A user can request SHA256 fingerprints or the full public keys. Both forms return the same set: to inspect one key, match its fingerprint in the list. A fingerprint identifies the key independently of its comment. If the caller has no keys in the model, the list is empty; this is not an error.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` to the model, or a {ref}`controller superuser <user-access-controller-superuser>`.

(removing-an-ssh-key)=
## Removing an SSH key

```{ibnote}
See also: {ref}`Juju CLI | Remove an SSH key <remove-an-ssh-key>`, [Terraform Provider for Juju | Remove an SSH key](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#remove-an-ssh-key)
```

Removal withdraws the caller's key authorization in the selected model, provided removals and changes are not blocked on the model. The same key remains authorized in any other model where the user registered it.

Juju matches the exact fingerprint, full public key, or comment. A comment shared by several of the caller's keys matches all of them; an identifier that matches nothing leaves the model unchanged and does not produce an error.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.
