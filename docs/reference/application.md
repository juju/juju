---
myst:
  html_meta:
    description: "Juju application reference: understand application structure, units, configuration, resources, relations, and lifecycle management."
---

(application)=
# Application

```{ibnote}
See also: {ref}`Juju CLI | Manage applications <manage-applications>`, {ref}`Terraform Provider for Juju | Manage applications <tfjuju:manage-applications>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Application in a workload model
:caption: A named application groups its units in one model. Here mysql/0 and mysql/1 belong to the mysql application and use its selected charm.
:alt: Inside a workload model, the mysql application contains units mysql/0 and mysql/1. An arrow from the application to a charm is labelled uses.
```

In Juju, an **application** is a named deployment of a {ref}`charm <charm>` in one {ref}`model <model>`. The charm defines what Juju manages; the application records how that charm is used in the model. The same charm can be deployed more than once in a model under different names. Each {ref}`unit <unit>` represents one instance of the application that Juju manages. An application can exist without units, for example after it has been scaled down to zero on Kubernetes.

The application holds shared {ref}`configuration <application-configuration>` and {ref}`storage requests <storage-requests>` for its units. The charm declares its explicit {ref}`relation <relation>` endpoints and the {ref}`actions <action>` that Juju can run on its units.

(deploying-an-application)=
## Deploying an application

```{ibnote}
See also: {ref}`Juju CLI | Deploy an application <deploy-an-application>`, {ref}`Terraform Provider for Juju | Deploy an application <tfjuju:deploy-an-application>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Recording an application deployment
:caption: Deployment records the desired application before the operator can tell whether its workload is ready. This sequence shows a successful single-charm create followed by a separate status request.
:alt: The client sends a single-charm deploy request. The controller records the application and any initial units and returns. A later client request reads application and unit status.
```

Deploying a charm establishes a named application in a model. Juju records the application and any initial units together. The units may still need machines or pods before they can start their workloads.

A deployment from Charmhub uses the name you supply or the name in the resolved charm metadata. For a charm already uploaded to the controller, the client must send the application name. The name must be available in the target model; repeating a name does not update the existing application.

With no requested count, a Charmhub deployment records one initial unit for a principal charm; deploying a subordinate charm records no initial units. With a local charm archive, a client can upload the charm before the application is created. For a Charmhub charm, Juju can create the application before all of its local resources have been uploaded. A failed upload after creation leaves the application in the model.

A Charmhub preview resolves the deployment without creating the application. It does not check whether the name is available, the charm settings are valid, or existing storage can be attached.

A controller request with multiple deployments can return successes and failures together; one rejected item does not undo another successful create. Attaching existing storage while deploying an already uploaded charm on a machine model requires a client that supports storage attachment on that route. When the Application API's `Deploy` method does not accept storage attachments, a single item requesting existing storage causes it to reject the whole request.

Deployment inputs and checks vary by model type and deployment route:

- **Placement and constraints**: On machine models, {ref}`placement directives <placement-directive>` select existing machines or containers, request new ones, or pass targets to the provider. Juju assigns the targets in order and records a new machine for each unit without a target. Charmhub uses the saved platform of named machine targets when no platform is requested; the machines must agree, including those named in excess of the unit count. An explicit platform must match theirs. Kubernetes pod placement uses supported {ref}`constraints <constraint>`, not placement directives.
- **Storage and devices**: {ref}`Storage requests <storage-requests>` set provisioning defaults for units. Attaching an existing instance during deploy is separate and requires one machine-model unit. The storage must be alive, unattached and compatible with the charm and selected machine; it does not select the machine. Kubernetes deployment refuses block storage metadata. Device settings name devices declared by the charm. Juju refuses to create the application if a required device is missing or its request is below the charm's minimum. Recording a device request does not add GPU resource requests for it to the Kubernetes pod.
- **Configuration and networking**: Deploy can supply charm configuration, record trust and bind the default or named endpoints to {ref}`spaces <space>`. Those settings belong to the application, not to one unit. Without an explicit binding default, Juju uses the model's default space or `alpha` if none is configured.
- **Bundles**: A {ref}`bundle <bundle>` applies its planned changes in order. It can name applications, map existing machines and override storage or devices for individual new applications. A listed change to the configuration of an existing application does not mean the bundle can apply it. Changing that configuration requires the {ref}`separate configuration operation <configuring-an-application>`. A failed bundle step can leave earlier changes in place. For example, {ref}`consuming an offer <consuming-an-offer>` can succeed even if integrating with the resulting {ref}`SAAS application <saas-application>` fails. For an already consumed offer, a bundle relation needs the {ref}`existing name of its SAAS application <saas-application-names>` in the target model.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can deploy, subject to change blocks. The controller applies those checks to Charmhub preview too. A bundle that creates or consumes offers must meet the separate permissions for {ref}`creating <creating-an-offer>` or {ref}`consuming <consuming-an-offer>` an offer.

(viewing-applications)=
## Viewing applications

```{ibnote}
See also: {ref}`Juju CLI | View details about an application <view-details-about-an-application>`
```

Model status lists applications and tracks their workloads. An exact details request uses the application name. A status filter can succeed with no match. An exact details request reports a missing application as an error for that entry, even if other entries succeed. Application details include the deployed charm, exposure settings and endpoint bindings. Stored {ref}`storage requests <reading-an-applications-storage-requests>` and attached storage instances are read separately.

When a charm has not set an explicit {ref}`application status <application-status>`, Juju derives it from the units' displayed statuses. With no units and no explicit status, it displays `unknown`.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` can view applications.

(configuring-an-application)=
## Configuring an application

```{ibnote}
See also: {ref}`Juju CLI | Configure an application <configure-an-application>`, {ref}`Terraform Provider for Juju | Configure an application <tfjuju:configure-an-application>`
```

An application starts with the charm's default values and any values supplied at deploy. After deployment, a configuration change sets individual keys to values the charm accepts. Resetting a key removes its override so the charm default applies. Application trust is a separate setting. Unit agents can run the charm's {ref}`configuration-change hook <hook-config-changed>` in response; a successful write does not establish that the charm has applied the change.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can change application configuration, subject to change blocks. A user with at least {ref}`model read access <model-read-access>` can read it.

(trusting-an-application)=
## Trusting an application

```{ibnote}
See also: {ref}`Juju CLI | Trust an application with a credential <trust-an-application-with-a-credential>`
```

A charm can require trust to use the model's cloud credential or to receive additional permissions in a Kubernetes cluster. Trust can be set at deployment, or granted and revoked later. Writing the trust value does not verify the resulting Kubernetes permissions.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can change the trust setting, subject to change blocks.

(scaling-an-application)=
## Scaling an application

```{ibnote}
See also: {ref}`Juju CLI | Scale an application horizontally <scale-an-application-horizontally>`, {ref}`Terraform Provider for Juju | Scale an application horizontally <tfjuju:scale-an-application-horizontally>`
```

On Kubernetes, scale sets the desired unit count. A request can set a non-negative count or change the current target by a relative amount, provided the target stays non-negative. Juju can accept a new target before the actual number of units has changed. Zero units leaves the application in the model; the controller application cannot be scaled to zero. On machine models, adding or removing units changes the unit count.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can change the desired scale, subject to change blocks.

(changing-application-constraints)=
## Changing application constraints

```{ibnote}
See also: {ref}`Juju CLI | Manage constraints for an application <manage-constraints-for-an-application>`, {ref}`Terraform Provider for Juju | Manage constraints for an application <tfjuju:manage-constraints-for-an-application>`
```

Changing the application constraints replaces its saved set. For subsequent provisioning, application values override model defaults for the same keys. Setting constraints does not resize an existing machine or guarantee that the provider can supply a match.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can replace application constraints, subject to change blocks. A user with at least {ref}`model read access <model-read-access>` can read the stored set.

(exposing-an-application)=
## Exposing an application

```{ibnote}
See also: {ref}`Juju CLI | Manage an application's public availability <manage-an-applications-public-availability-over-the-network>`, {ref}`Terraform Provider for Juju | Manage an application's public availability <tfjuju:manage-an-applications-public-availability-over-the-network>`
```

A charm can ask Juju to open the ports its workload uses. On a machine cloud, exposing the application sets rules for which sources can reach those ports. On Kubernetes, Juju updates the Service ports it manages when the charm opens or closes a port. The saved CIDR and space restrictions do not govern access to those ports.

On machine clouds, a rule for a named endpoint takes precedence over the default rule for that endpoint. An exposure request with no source restrictions uses the IPv4 and IPv6 wildcard ranges; whether IPv6 rules take effect depends on provider support. Changing a rule replaces the saved rule for the same endpoint; a request naming an unknown endpoint or space is refused. Removing a named rule can put the endpoint back under the default rule; removing all exposure clears both kinds of rule. A port shared across endpoints can still be accessible under another rule.

Exposure by itself does not verify reachability.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can change exposure, subject to change blocks. Juju does not unexpose the controller application.

(changing-application-space-bindings)=
## Changing application space bindings

```{ibnote}
See also: {ref}`Juju CLI | Change space bindings <change-space-bindings-for-an-application>`, {ref}`Terraform Provider for Juju | Change space bindings <tfjuju:change-space-bindings-for-an-application>`
```

A binding selects a {ref}`space <space>` for an application endpoint or for endpoints that use the default. Bindings can be set at deploy or updated on the existing application. The target model must support spaces. Juju checks names and, if a saved binding changes, checks whether existing units are in all requested spaces. For a standalone binding change, force bypasses the unit check, not name validation, and does not move the units.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can change bindings, subject to change blocks.

(refreshing-an-application)=
## Refreshing an application

```{ibnote}
See also: {ref}`Juju CLI | Upgrade an application <upgrade-an-application>`, {ref}`Terraform Provider for Juju | Upgrade an application <tfjuju:upgrade-an-application>`
```

Refreshing selects a charm revision or changes the application to another charm. Juju can stage resources before the application accepts the change. Juju checks the new charm against the application's existing relations, storage and relevant bindings. Kubernetes refuses changes to the charm's storage definitions; changing the recorded storage directives does not resize volumes.

A refresh that exits as up to date can leave proposed binding and storage changes unapplied. When a refresh does proceed, bindings for names absent from the replacement charm can be dropped. Changing {ref}`application configuration <configuring-an-application>` or {ref}`trust <trusting-an-application>` is a separate operation. After the application records a new charm, its units still have upgrade work to do.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can refresh. The normal refresh path also checks the model's change block. Requesting a forced unit upgrade bypasses that block, but still requires model write access.

(removing-an-application)=
## Removing an application

```{ibnote}
See also: {ref}`Juju CLI | Remove an application <remove-an-application>`, {ref}`Terraform Provider for Juju | Remove an application <tfjuju:remove-an-application>`
```

A removal preview lists the named application's units and how their attached storage will be handled, but does not start removal. Actual removal marks the application and associated entities for cleanup before scheduling removal jobs, so an error can leave the application marked for removal. Its units and relations must disappear before Juju can delete the application record. Ordinary Kubernetes removal also waits for provider-managed resources to clear. Force can skip that wait without bypassing the requirement to remove units and relations. In a request for multiple applications, some can start removal while others fail.

Removing an application can destroy its units' storage and backing. If the request does not ask Juju to destroy it, Juju detaches eligible storage; storage that cannot be detached may still be destroyed. Removing a {ref}`SAAS application <removing-a-saas-application>` uses a separate operation.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can remove an application, subject to change and removal blocks. The controller application cannot be removed this way.

(high-availability-for-an-application)=
## High availability for an application

```{ibnote}
See also: {ref}`Juju CLI | Make an application highly available <make-an-application-highly-available>`, [Terraform Provider for Juju | Make an application highly available](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-applications/#make-an-application-highly-available)
```

Application high availability protects the service the workload provides. Adding units may not be enough: depending on the charm, the workload can also need configuration or integrations to keep serving after losing a unit.

(application-endpoint)=
## Application endpoint

An application endpoint is a named point at which the application can participate in a {ref}`relation <relation>`. The {ref}`charm declaration <declaring-relation-endpoints>` gives its role and interface. Juju {ref}`matches provider and requirer endpoints <matching-relation-endpoints>` when adding a pair and {ref}`creates each peer relation <creating-peer-relations>` with the application.

Juju reads explicit application endpoints from `metadata.yaml` in the packaged charm.

For example, the `mysql` charm declares a provider endpoint named `mysql` for the `mysql` interface. It can match a requirer for that interface even if the requirer's endpoint has a different name.

```{ibnote}
See more: [GitHub | `mysql-operator` > `metadata.yaml`](https://github.com/canonical/mysql-operator/blob/2bd2bcc65590937dab18d1d9b0fe21a445557bb6/metadata.yaml#L35), [Charmhub | `mysql`](https://charmhub.io/mysql/integrations#mysql)
```

The {ref}`implicit juju-info endpoint <the-implicit-juju-info-relation-endpoint>` lets a subordinate attach to a principal that lacks a suitable charm-specific endpoint.

(reading-an-applications-storage-requests)=
## Reading an application's storage requests

The Application API's `GetApplicationStorage` method returns each application's {ref}`storage requests <storage-requests>` keyed by the charm's storage names. Each entry gives the count per unit, size in MiB and source. Each requested application has its own result.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` can read the requests.

**Errors:** Reading an application's storage requests can return this error:

- *Error message:* `application "<name>" not found`. *Trigger:* The selected model has no application with that name. *What to do:* Check the application name in that model.

(removing-a-related-application)=
## Removing a related application

```{ibnote}
See also: {ref}`Juju CLI | Remove an application <remove-an-application>`
```

Removing a deployed application schedules {ref}`removal of its relations <requesting-relation-removal>`, including its peer relations. Before marking the application dead, Juju checks for remaining units and relations.
