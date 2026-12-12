---
myst:
  html_meta:
    description: "Manage SSH keys in Juju: add, list, import, and remove public keys for secure access to machines and controllers."
---

(manage-ssh-keys)=
# How to manage SSH keys

```{ibnote}
See also: {ref}`ssh-key`
```

This document shows how to manage the {ref}`SSH public keys <ssh-key>` used to access machines and units in a {ref}`model <model>` with the {ref}`Juju CLI <juju-cli>`.

(add-an-ssh-key)=
## Add an SSH key

```{ibnote}
See also: {ref}`adding-an-ssh-key`
```

To add a public SSH key to a model, sign in as the Juju user who will use the key and run `juju add-ssh-key` with the contents of the `.pub` file (not the private key):

```text
juju add-ssh-key "$(cat ~/.ssh/id_ed25519.pub)"
```

Pass `-m <model>` to target a model other than the current one. You can confirm the registered fingerprint with `juju ssh-keys`.

```{ibnote}
See more: {ref}`command-juju-add-ssh-key`
```

(import-an-ssh-key)=
## Import an SSH key

```{ibnote}
See also: {ref}`importing-ssh-keys`
```

To import public SSH keys from GitHub (`gh:`) or Launchpad (`lp:`) into a model, use `juju import-ssh-key`:

```text
juju import-ssh-key gh:phamilton
```

```{note}
`juju import-ssh-key` always adds the keys to the Juju user named `admin`, regardless of the GitHub or Launchpad username. To authorize a key for another Juju user, sign in as that user and {ref}`add the public key <add-an-ssh-key>` instead.
```

```{ibnote}
See more: {ref}`command-juju-import-ssh-key`
```

(view-the-available-ssh-keys)=
## View the available SSH keys

```{ibnote}
See also: {ref}`listing-ssh-keys`
```

To list your SSH key fingerprints in the current model, run:

```text
juju ssh-keys
```

Pass `--full` to show the full public keys, or `-m <model>` to list keys in another model:

```text
juju ssh-keys -m production --full
```

```{ibnote}
See more: {ref}`command-juju-ssh-keys`
```

(use-an-ssh-key)=
## Use an SSH key

```{ibnote}
See also: {ref}`ssh-server-access`
```

To connect to a machine or unit using a specific private key, pass it with `--ssh-key` (its matching public key must already be {ref}`added to the model <add-an-ssh-key>`):

```text
juju ssh --ssh-key ~/.ssh/id_ed25519 mysql/0
```

```{ibnote}
See more: {ref}`command-juju-ssh`
```

```{note}
A `user@` prefix on the target does not select the login account on the default jump route; a machine session always logs in as `ubuntu`. To connect as a different account, use `--direct` mode instead, where `user@target` does select the account.
```

````{dropdown} Example: Use a FIDO/U2F security key (e.g. YubiKey)
:color: success

If you installed Juju as a snap, connect the `u2f-devices` interface first (it is not auto-connected):

```text
sudo snap connect juju:u2f-devices
```

Generate a device-backed key, add its public key to the model, and pass the private key with `--ssh-key`:

```text
ssh-keygen -t ed25519-sk -f ~/.ssh/id_ed25519_sk
juju add-ssh-key "$(cat ~/.ssh/id_ed25519_sk.pub)"
juju ssh --ssh-key ~/.ssh/id_ed25519_sk mysql/0
```
````

(remove-an-ssh-key)=
## Remove an SSH key

```{ibnote}
See also: {ref}`removing-an-ssh-key`
```

To remove an SSH key from a model, list your keys with `juju ssh-keys` to find the key's `SHA256:` fingerprint, then pass it to `juju remove-ssh-key`:

```text
juju ssh-keys -m production
juju remove-ssh-key -m production SHA256:<fingerprint>
```

You can also match by full public key or key comment, though matching a comment removes every key of yours in that model that shares the comment.

```{ibnote}
See more: {ref}`command-juju-remove-ssh-key`
```

