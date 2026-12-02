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

Adding a key authorizes it for your Juju user in the selected model. Each key must be a valid public key, must not use Juju's reserved `juju-system-key` comment, and must not duplicate a fingerprint already registered for your user in that model. Adding multiple keys is all-or-nothing: if any key is refused, none are added.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.

(importing-ssh-keys)=
## Importing SSH keys

```{ibnote}
See also: {ref}`Juju CLI | Import SSH keys <import-an-ssh-key>`, [Terraform Provider for Juju | Add keys from GitHub or Launchpad](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#add-an-ssh-key)
```

Importing fetches public keys from a GitHub (`gh:<account>`) or Launchpad (`lp:<account>`) account into the selected model, skipping keys already registered for the target user and rejecting keys that use the reserved `juju-system-key` comment. Later changes on GitHub or Launchpad do not sync automatically.

Each source is processed independently, so a failure on one does not undo keys imported from another. The {ref}`Juju CLI import command <import-an-ssh-key>` always imports for the Juju user `admin`; to authorize keys for another user, sign in as that user and {ref}`add the public key <add-an-ssh-key>`.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.

(listing-ssh-keys)=
## Listing SSH keys

```{ibnote}
See also: {ref}`Juju CLI | List SSH keys <view-the-available-ssh-keys>`, [Terraform Provider for Juju | Query SSH keys in a model](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-models/#define-what-you-want-to-query-for)
```

Listing returns only your own keys in the selected model (even if you are a model admin), as SHA256 fingerprints or full public keys. An empty list means no keys are registered and is not an error.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` to the model, or a {ref}`controller superuser <user-access-controller-superuser>`.

(removing-an-ssh-key)=
## Removing an SSH key

```{ibnote}
See also: {ref}`Juju CLI | Remove an SSH key <remove-an-ssh-key>`, [Terraform Provider for Juju | Remove an SSH key](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#remove-an-ssh-key)
```

Removing a key withdraws its authorization for your user in the selected model without affecting other models where the same key is registered.

Keys are matched by exact SHA256 fingerprint, full public key, or comment. A shared comment matches every key of the user in that model with that comment; an unmatched identifier makes no changes and is not an error.

**Who can do this:** A {ref}`model admin <user-access-model-admin>` or a {ref}`controller superuser <user-access-controller-superuser>`.
