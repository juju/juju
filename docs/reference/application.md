---
myst:
  html_meta:
    description: "Juju application reference: understand application structure, units, configuration, resources, relations, and lifecycle management."
---

(application)=
# Application

```{ibnote}
See also: {ref}`manage-applications`
```

In Juju, an **application** is a running abstraction of a {ref}`charm <charm>` in the Juju {ref}`model <model>`. It is whatever software is defined by the charm. This could correspond to a traditional software package but it could also be less or more.

An application is always hosted within a {ref}`model <model>` and consists of one or more {ref}`units <unit>`.

An application can have {ref}`resources <charm-resource>`, a {ref}`configuration <application-configuration>`, the ability to form {ref}`relations <relation>`, and {ref}`actions <action>`.

(application-endpoint)=
## Application endpoint

An application endpoint is a named point at which the application can participate in a {ref}`relation <relation>`. The {ref}`charm declaration <declaring-relation-endpoints>` gives its role and interface. Juju {ref}`matches provider and requirer endpoints <matching-relation-endpoints>` when adding a pair and {ref}`creates each peer relation <creating-peer-relations>` with the application.

For example, the `mysql` charm declares a provider endpoint named `mysql` for the `mysql` interface. It can match a requirer for that interface even if the requirer's endpoint has a different name.

```{ibnote}
See more: [GitHub | `mysql-operator` > `metadata.yaml`](https://github.com/canonical/mysql-operator/blob/2bd2bcc65590937dab18d1d9b0fe21a445557bb6/metadata.yaml#L35), [Charmhub | `mysql`](https://charmhub.io/mysql/integrations#mysql)
```

The {ref}`implicit juju-info endpoint <the-implicit-juju-info-relation-endpoint>` lets a subordinate attach to a principal that lacks a suitable charm-specific endpoint.

(reading-an-applications-storage-requests)=
## Reading an application's storage requests

The Application API's `GetApplicationStorage` method returns each application's {ref}`storage requests <storage-requests>` keyed by the charm's storage names. Each entry gives the count per unit, size in MiB and source. Each requested application has its own result.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` can read the requests.

**Errors:** Reading an application's storage requests can return this error:

- *Error message:* `application "<name>" not found`. *Trigger:* The selected model has no application with that name. *What to do:* Check the application name in that model.

(removing-a-related-application)=
## Removing a related application

```{ibnote}
See also: {ref}`Juju CLI | Remove an application <remove-an-application>`
```

Removing a deployed application schedules {ref}`removal of its relations <requesting-relation-removal>`, including its peer relations. Before marking the application dead, Juju checks for remaining units and relations.
