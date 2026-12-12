---
myst:
  html_meta:
    description: "View and manage subnets in Juju. Understand how to list and work with network subnets across cloud deployments."
---

(manage-subnets)=
# How to manage subnets

```{ibnote}
See also: {ref}`subnet`
```

## List subnets

To view the subnets known to `juju`, run:

```text
juju subnets
```

````{dropdown} Example output

```
subnets:
  172.31.0.0/20:
    type: ipv4
    provider-id: subnet-9b4ed4fc
    provider-network-id: vpc-54a7112e
    status: in-use
    space: alpha
    zones:
    * us-east-1c
  172.31.16.0/20:
    type: ipv4
    provider-id: subnet-eca389a6
    provider-network-id: vpc-54a7112e
    status: in-use
    space: alpha
    zones:
    * us-east-1a
...
```

````

```{ibnote}
See more: {ref}`command-juju-subnets`
```

(move-a-subnet-to-another-space)=
## Move a subnet to another space

```{ibnote}
See also: {ref}`Moving subnets between spaces <moving-subnets-between-spaces>`
```

To move a subnet in a machine model where Juju manages spaces, pass an existing destination space and the subnet CIDR to `juju move-to-space`. Choose a CIDR that identifies exactly one subnet in the model. For example, to move `172.31.16.0/20` to `db-space`:

```text
juju move-to-space db-space 172.31.16.0/20
```

````{dropdown} Example output
```text

Subnet 172.31.16.0/20 moved from alpha to db-space

```
````

```{ibnote}
See more: {ref}`command-juju-move-to-space`
```
