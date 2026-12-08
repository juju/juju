---
myst:
  html_meta:
    description: "How Juju discovers subnets, lists the ranges recorded in a model, and looks up a subnet by its exact CIDR."
---

(subnet)=
# Subnet

```{ibnote}
See also: {ref}`Juju CLI | Manage subnets <manage-subnets>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Subnet in a model
:caption: A model records the address range of a subnet it learns about. This example shows a range reported by the cloud and the corresponding subnet record in the model.
:alt: The cloud reports a subnet with range 10.0.1.0/24. The Juju model contains a subnet record with the same range.
```

In Juju, a subnet is a recorded IP network range written in CIDR notation, such as `10.0.1.0/24`. The {ref}`model <model>` keeps the record so you can identify its network ranges and the {ref}`spaces <space-membership>` they belong to.

(subnet-identity)=
## Subnet identity

A subnet's CIDR describes its address range. Different provider networks can use the same range, so a CIDR need not identify a unique subnet in the model. Provider subnet and network IDs, where reported, distinguish the backing resources.

Each subnet has one {ref}`space assignment <space-membership>` at a time. {ref}`Moving the subnet to another space <moving-subnets-between-spaces>` changes the assignment, not the cloud network.

(discovering-subnets)=
## Discovering subnets

```{ggarch}
:file: ../juju.ggarch
:view: Subnet rediscovery
:caption: Rediscovery adds newly reported subnets alongside matching records already in the model. In this example, the cloud reports two ranges on a network that supplies subnets but not spaces. Juju matches the first range to an existing record and adds a record for the second.
:alt: The cloud reports 10.0.1.0/24 and 10.0.2.0/24. In the model, Juju keeps the matching record for 10.0.1.0/24 and adds a new record for 10.0.2.0/24.
```

Juju discovers subnets on {ref}`controller <controller>` bootstrap and when it creates a model. It reads them from the spaces the {ref}`cloud <cloud>` supplies, or directly from the cloud if it supplies subnets without spaces. A cloud that does not expose networking can skip discovery; other discovery failures prevent bootstrap or model creation from completing.

Juju repeats subnet discovery when you {ref}`reload spaces <reloading-spaces>`. When the cloud supplies subnets without spaces, Juju adds new ranges and reconciles matching records. A range missing from the new provider list does not by itself cause Juju to remove its record.

On subnet-only rediscovery, if a subnet appears with the same CIDR and provider network as an existing subnet but with a different provider ID, Juju records the replacement. It keeps the old record if any addresses still refer to it, and removes the old record otherwise. If the cloud reports a changed range for an existing provider subnet ID, Juju keeps the existing range.

Juju can also learn subnets from the addresses of machines it did not provision. It can record a single-address subnet when an address matches multiple ranges, or when an unmatched, non-loopback address already has a single-address prefix.

On a {ref}`Kubernetes cloud <kubernetes-cloud>`, Juju discovers pod address ranges. If it cannot discover a pod range, it records the catch-all CIDRs `0.0.0.0/0` and `::/0`. Those records do not mean the pods use those ranges.

When a model transfer carries the model database, its subnet records and zone associations transfer with it. When a transfer instead carries a model description, Juju imports the machine model's subnet records but uses catch-all records for a Kubernetes model.

(listing-subnets)=
## Listing subnets

```{ibnote}
See also: {ref}`Juju CLI | List subnets <list-subnets>`
```

The controller lists subnet records from the model. Each record includes its CIDR, space, and any reported provider IDs and {ref}`availability zone associations <availability-zones-and-subnets>`. To discover newly reported subnets after a cloud change, {ref}`reload spaces <reloading-spaces>`.

The list can be filtered by exact space name, exact recorded zone name, or both. Subnets with no recorded zones are omitted when filtering by zone name. A zone filter is not a check that a zone exists or is currently available.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.

(looking-up-subnets-by-cidr)=
## Looking up subnets by CIDR

Exact lookup is available through the controller's [`SubnetsByCIDR` API](https://github.com/juju/juju/blob/11bc591cad40ddbaba5e41cf28c0cdd2f4d517ce/api/client/subnets/subnets.go#L61-L80) for the selected model.

A lookup for `10.0.1.0/24` returns records whose CIDR is exactly `10.0.1.0/24`. A lookup for `10.0.0.0/16` does not return records for subnets within that range, such as `10.0.1.0/24`.

Supply canonical CIDR notation, with host bits set to zero. A non-canonical CIDR such as `10.0.1.5/24` returns an error for that input; the API does not normalize it to `10.0.1.0/24`.

The controller API returns no records for an unmatched range and a separate subnet ID for each match when the range is shared. These IDs let clients select the record they intend to use when {ref}`moving subnets between spaces <moving-subnets-between-spaces>`.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.
