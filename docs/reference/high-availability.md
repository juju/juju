---
myst:
  html_meta:
    description: "What high availability means in Juju and how it differs for controllers and applications."
---

(high-availability)=
# High availability (HA)

High availability (HA) is the ability of a service to keep working when one of the instances providing it fails. In Juju, high availability applies separately to the controller API and to the services that applications provide.

Losing a controller instance can interrupt access to the Juju API even while workloads keep running. With {ref}`controller high availability <controller-ha>`, the remaining instances can continue serving requests.

(application-high-availability)=
Losing an application unit can interrupt the service it provides even while the controller is healthy. See {ref}`high-availability-for-an-application` for what the workload needs to keep serving after a failure.
