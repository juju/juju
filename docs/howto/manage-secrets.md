---
myst:
  html_meta:
    description: "Learn to add, view, update, grant, revoke, and remove secrets in Juju for managing API keys, credentials, and sensitive application data."
---

(manage-secrets)=
# How to manage secrets

```{ibnote}
See also: {ref}`secret`
```

Charms can use relations to share secrets, such as API keys, a database’s address, credentials and so on. This document demonstrates how to interact with them as a Juju user.

(add-a-secret)=
## Add a secret

```{ibnote}
See also: {ref}`creating-a-secret`
```

To add a user secret named `dbpassword` with one example key and value, run:

```text
$ juju add-secret dbpassword foo=bar
secret:copp9vfmp25c77di8nm0
```

Keep the returned URI if you need to pass the secret to an application. To load secret values from a YAML or JSON file rather than putting them on the command line, pass `--file` with the file path.

```{ibnote}
See more: {ref}`command-juju-add-secret`
```

(view-all-the-available-secrets)=
## View all the available secrets

```{ibnote}
See also: {ref}`listing-secrets`
```

To list the user and charm secrets in the current model, run:

```text
juju secrets
```

To list the charm secrets owned by the application `mysql`, use the application tag rather than the name shown in the owner column:

```text
juju secrets --owner application-mysql
```

Use the unit-owner filter to {ref}`list secrets owned by a particular unit <list-secrets-owned-by-a-unit>`. You can also select another model or output format with the command options.

```{ibnote}
See more: {ref}`command-juju-secrets`
```

(view-details-about-a-secret)=
## View details about a secret

```{ibnote}
See also: {ref}`inspecting-a-secret`
```

To look up a secret's metadata and grants, pass its URI:

```text
juju show-secret secret:copp9vfmp25c77di8nm0
```

To inspect the {ref}`recorded backend of each revision <secret-revision-backend>`, add `--revisions`. Add `--reveal` instead if you need the actual values. The two options cannot be combined. Revealed values appear in the output; do not capture or share that output if it contains credentials.

```{ibnote}
See more: {ref}`command-juju-show-secret`
```

(grant-access-to-a-secret)=
## Grant access to a secret

```{ibnote}
See also: {ref}`granting-access-to-a-secret`
```

To give `mysql` read access to a user secret named `dbpassword` in the same model, run:

```text
juju grant-secret dbpassword mysql
```

```{ibnote}
See more: {ref}`command-juju-grant-secret`
```

If the charm accepts a secret through configuration, set that option to the exact URI returned when you created the secret:

```text
juju config <application> <secret-option>=<secret-uri>
```

```{ibnote}
See more: {ref}`command-juju-config`
```

(update-a-secret)=
## Update a secret

```{ibnote}
See also: {ref}`updating-a-secret`, {ref}`obsolete-secret-revisions`
```

To replace a user secret's content, supply every key you want the new revision to contain. For example, replace the contents of a secret used to hold one token:

```text
juju update-secret secret:copp9vfmp25c77di8nm0 token=example-token
```

Leave automatic pruning off if you need to keep obsolete revisions. To enable it for this secret, run `juju update-secret` with the secret URI and `--auto-prune`.

```{ibnote}
See more: {ref}`command-juju-update-secret`
```

(revoke-access-to-a-secret)=
## Revoke access to a secret

```{ibnote}
See also: {ref}`revoking-access-to-a-secret`
```

To withdraw `mysql`'s grant on the user secret `dbpassword`, run:

```text
juju revoke-secret dbpassword mysql
```

```{ibnote}
See more: {ref}`command-juju-revoke-secret`
```

(remove-a-secret)=
## Remove a secret

```{ibnote}
See also: {ref}`removing-a-secret`
```

Before removing secret content, confirm with the application or charm operator that none of its units still need it. Revision metadata from `juju show-secret --revisions` does not show what each unit reads.

To keep other revisions, specify a positive revision number. For example, to remove revision 1:

```text
juju remove-secret secret:copp9vfmp25c77di8nm0 --revision 1
```

```{warning}
Do not pass zero or a negative number to `--revision`. Juju treats either as if you left out the flag and requests removal of the entire secret.
```

To remove the entire user secret, omit the revision option:

```text
juju remove-secret secret:copp9vfmp25c77di8nm0
```

```{ibnote}
See more: {ref}`command-juju-remove-secret`
```

