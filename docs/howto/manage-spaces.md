---
myst:
  html_meta:
    description: "Learn how to create, view, rename, and delete network spaces in Juju for organizing subnets and controlling application networking."
---

(manage-spaces)=
# How to manage spaces

```{ibnote}
See also: {ref}`space`
```

This document shows how to work with spaces.

(add-a-space)=
## Add a space

```{ibnote}
See also: {ref}`Creating a space <creating-a-space>`
```

To create a space in a {ref}`machine model where Juju manages spaces <space-support-by-model-and-cloud>`, use the `add-space` command followed by an unused name and any existing subnet CIDRs you want to assign. For example, to create `db-space` with subnet `172.31.0.0/20`:

```text
juju add-space db-space 172.31.0.0/20
```

````{dropdown} Example output
```text
added space "db-space" with subnets 172.31.0.0/20
```
````

```{ibnote}
See more: {ref}`command-juju-add-space`
```

To create a {ref}`MAAS-managed space <maas-machine-networking-behavior>`, define it and assign at least one subnet in MAAS, then {ref}`reload spaces <reload-spaces>` in Juju.

(reload-spaces)=
## Reload spaces

```{ibnote}
See also: {ref}`Reloading spaces <reloading-spaces>`
```

To pick up network changes from the cloud, first make sure any new MAAS space has at least one subnet. Then run the `reload-spaces` command:

```text
juju reload-spaces
```

```{ibnote}
See more: {ref}`command-juju-reload-spaces`
```

(view-available-spaces)=
(list-spaces)=
## List spaces

```{ibnote}
See also: {ref}`Listing spaces <listing-spaces>`
```

To list the spaces in the model and their associated subnets, run the `spaces` command:

```text
juju spaces
```

````{dropdown} Example output
```text
$ juju spaces
Name   Space ID                              Subnets
alpha  656b4a82-e28c-53d6-a014-f0dd53417eb6  172.31.0.0/20
                                             172.31.16.0/20
```
````

To list only the space names, use `--short`. To list spaces in another model, use `--model`.

```{ibnote}
See more: {ref}`command-juju-spaces`
```

(view-details-about-a-space)=
(inspect-a-space)=
## Inspect a space

```{ibnote}
See also: {ref}`Inspecting a space <inspecting-a-space>`
```

To inspect an existing space, use the `show-space` command followed by its name. For example, to inspect `alpha`:

```text
juju show-space alpha
```

To select another model or output format, pass `--model` or `--format`.

```{ibnote}
See more: {ref}`command-juju-show-space`
```

(rename-a-space)=
## Rename a space

```{ibnote}
See also: {ref}`Renaming a space <renaming-a-space>`
```

To rename a space in a machine model where Juju manages spaces, first check whether the {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>` or {ref}`default-space <model-config-default-space>` setting names it. These settings select a space by name and keep the old name after a rename.

Then pass the old name and an unused new name to the `rename-space` command. For example, to rename `db-space` to `public-space`:

```text
juju rename-space db-space public-space
```

````{dropdown} Example output
```text
renamed space "db-space" to "public-space"
```
````

```{ibnote}
See more: {ref}`command-juju-rename-space`
```

(move-subnets-between-spaces)=
## Move subnets between spaces

```{ibnote}
See also: {ref}`Moving subnets between spaces <moving-subnets-between-spaces>`
```

To change the space of an existing subnet, {ref}`move the subnet by CIDR <move-a-subnet-to-another-space>`.

(remove-a-space)=
## Remove a space

```{ibnote}
See also: {ref}`Removing a space <removing-a-space>`
```

To remove a space, first check that you are in a machine model where Juju manages spaces and that the name is neither `alpha` nor the controller's {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>`. Juju moves the space's subnets to `alpha` when it removes the space.

```{warning}
If Juju reports a constraint or binding that uses the space, resolve that dependency before retrying. A reported binding can come from an application's endpoint exposure. Do not retry with `--force` if Juju reports `juju-mgmt-space`: the CLI can report success without removing the space.
```

Then use the `remove-space` command followed by the space name. For example, to remove `public-space`:

```text
juju remove-space public-space
```

````{dropdown} Example output
```text
removed space "public-space"
```
````

```{ibnote}
See more: {ref}`command-juju-remove-space`
```

