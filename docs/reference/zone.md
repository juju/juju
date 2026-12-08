---
myst:
  html_meta:
    description: "Availability zones in Juju: provider availability, subnet associations, and how Juju selects where to provision machines."
---

(zone)=
(availability-zone)=
# Availability zone

```{ggarch}
:file: ../juju.ggarch
:view: Availability zones in a cloud region
:caption: Availability zones separate locations where a cloud can place machines. In this example, two machines run in different zones of the same cloud region.
:alt: One cloud region contains two availability zones. One machine runs in the first zone and another in the second.
```

In Juju, an availability zone is a location defined by a {ref}`cloud <cloud>` provider for placing resources. If one zone goes down on a cloud with isolated zones, {ref}`machines <machine>` in other zones can keep running.

(availability-zone-names-and-availability)=
## Listing availability zones

The controller's [`AllZones` API](https://github.com/juju/juju/blob/11bc591cad40ddbaba5e41cf28c0cdd2f4d517ce/apiserver/facades/client/subnets/subnets.go#L89-L106) lists the zone names and availability reported by the model's cloud provider. A provider can list a zone even when it is unavailable for new placements. If the provider does not expose zone discovery or reports no zones, the API returns an empty inventory.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` can query the controller API.

(availability-zones-and-subnets)=
## Zones recorded for a subnet

Juju can record more than one zone for a single {ref}`subnet <subnet>`. These associations are part of the subnet's {ref}`record in the model <listing-subnets>`, not a report of current zone availability. When Juju reuses a subnet record on rediscovery, a changed, nonempty list from the provider replaces its recorded zones. If the provider supplies no zones for that record, Juju keeps the existing list.

(selecting-an-availability-zone)=
## Selecting an availability zone

```{ggarch}
:file: ../juju.ggarch
:view: Availability zone required by subnet and volume
:caption: Network and storage requirements can narrow a machine's placement to the same availability zone. In this EC2 example, the requested subnet and the existing volume both require us-east-1a. Juju cannot honor the request if they require different zones.
:alt: An EC2 subnet and an existing volume both point to availability zone us-east-1a, the zone required by both resources.
```

When a machine cloud supports availability zones, Juju uses the {ref}`zone constraint <constraint-zones>` and provider-specific requirements to determine eligible placement. A {ref}`placement directive <placement-directive-zone>`, a requested subnet, or an existing volume can narrow the choice, depending on the provider. On EC2, for example, the requested subnet and existing volumes must be in the same zone.

When both the zone constraint and the placement directive restrict a machine's eligible zones, Juju needs a zone that satisfies both. If the directive selects a zone outside the constraint, Juju cannot provision the machine.

When several eligible zones remain, Juju prefers zones with fewer machines. For a machine in a distribution group, Juju counts only that group's machines. It chooses at random among equally preferred zones. When Juju retries a provisioning failure that may be specific to the zone, it tries another eligible zone if one remains untried. If the provider reports a zone already known to the model, Juju records it as the instance's actual placement.

For a workload on a {ref}`Kubernetes cloud <kubernetes-cloud>`, the zone constraint limits scheduling to nodes whose zone labels match. Kubernetes still decides which matching node runs the pod.
