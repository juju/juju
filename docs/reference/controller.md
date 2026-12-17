---
myst:
  html_meta:
    description: "Juju controller reference: models, API access, configuration, high availability, upgrades, and teardown."
---

(controller)=
# Controller

```{ibnote}
See also: {ref}`Juju CLI | Manage controllers <manage-controllers>`, {ref}`Terraform Provider for Juju | Manage controllers <tfjuju:manage-controllers>`
```

```{ggarch}
:file: ../juju.ggarch
:view: controller-overview
:caption: A controller records the desired state of a model and coordinates the work to bring it to that state. Here the client requests a change to a workload model.
:alt: The client requests a change from the controller. The controller reconciles the workload model with its desired state.
```

In Juju, a **controller** is the control plane that manages {ref}`models <model>` and serves the Juju API. It records the desired state of those models and coordinates the work of bringing them to that state.

(controller-architecture)=
## Controller architecture

```{ggarch}
:file: ../juju.ggarch
:view: controller-unit-architecture
:caption: A controller unit runs the control plane and the charm that configures it. The controller agent serves the Juju API and runs Dqlite in the same process. The unit agent runs the charm's hooks.
:alt: Inside the controller model, the controller application contains a unit. The controller agent box contains the Juju API and its local Dqlite node. The client and the unit agent both call the API. The unit agent runs hooks for the juju-controller charm, which configures the controller agent through local sockets.
```

A controller runs in a dedicated {ref}`model <model>` named `controller`. The controller and that model have separate UUIDs. The model contains the `controller` {ref}`application <application>`, which runs as one or more {ref}`units <unit>`.

On a {ref}`machine cloud <machine-cloud>`, each unit runs on a {ref}`machine <machine>`. On a {ref}`Kubernetes cloud <kubernetes-cloud>`, each runs in a pod. A {ref}`unit agent <unit-agent>` runs hooks for the `juju-controller` charm on machine clouds and the `juju-controller-k8s` charm on Kubernetes. On the same machine or pod, the {ref}`controller agent <controller-agent>` serves the API for {ref}`clients <client>` and workload agents and runs a {ref}`Dqlite node <controller-storage>` in the same process. In a highly available controller, that node belongs to the {ref}`controller's database cluster <controller-ha>`. It is not a separate database for the unit.

The controller agent is the charm's workload, but Juju starts the agent; the charm does not. The charm communicates with the running agent through local Unix sockets.

The controller model stays on the bootstrap cloud. A controller can also manage workload models on other {ref}`clouds registered with it <adding-a-cloud>`; those clouds provide workload infrastructure without hosting the control plane.

(controller-storage)=
## Controller storage

Controller storage holds Juju's records of which models exist and what runs in each one, as well as files such as charm archives. Juju keeps the records in separate databases:

- The controller database records controller-wide state, including which models the controller manages.
- The controller model database records the state of the {ref}`controller model <controller-architecture>`, including the `controller` application and its units.
- Each workload model has its own database for that model's state.

All three kinds are {ref}`Dqlite databases <database>`. Juju stores blobs, such as charm archives, outside the databases, on the controller filesystem by default.

On Kubernetes, controller pods use persistent volume claims for controller data. At bootstrap, Juju uses the storage class of the {ref}`storage pool <storage-pool>` named by the controller model's {ref}`storage-default-filesystem-source <model-config-storage-default-filesystem-source>` configuration key if that pool has a `storage-class` attribute. Otherwise, Juju discovers a class. A pool that does not exist or a named class that is unavailable causes bootstrap to fail.

(controller-api-addresses)=
## Controller API addresses

```{ggarch}
:file: ../juju.ggarch
:view: controller-api-paths
:caption: On machine clouds, clients and workload agents use per-instance API addresses. On Kubernetes, they use the shared API Service instead of choosing a controller pod.
:alt: A client or workload agent connects to a controller replica by its machine address, or to a shared Kubernetes Service that routes to a controller pod.
```

A Juju {ref}`client <client>` or {ref}`workload agent <agent>` reaches the controller through its advertised API addresses. The API listens on TCP port `17070` by default, or `443` when bootstrap uses {ref}`autocert-dns-name <controller-config-autocert-dns-name>`. The {ref}`api-port <controller-config-api-port>` configuration key is read-only. A proxy or cloud Service may expose the API on a different port.

On a machine cloud, the controller advertises addresses of its instances. The {ref}`juju-mgmt-space <controller-config-juju-mgmt-space>` configuration key makes Juju prefer addresses in the named {ref}`network space <space>` for agents and controller peers. If an instance has no eligible address in that space, Juju falls back to its other eligible addresses. This key neither filters addresses advertised to ordinary clients nor restricts network access to the API.

On Kubernetes, clients and agents use the shared controller Service rather than individual pods. Clients prefer public addresses; agents prefer addresses local to the cloud. The Service type determines where the API is reachable. The management-space key does not select Kubernetes addresses.

(controller-ha)=
## Controller high availability

```{ggarch}
:file: ../juju.ggarch
:view: controller-ha
:caption: Controller high availability depends on database quorum, not just on the number of instances. In this example, each of the three instances runs a Dqlite voter, and the leader replicates state to the other two.
:alt: One logical controller has three instances. The Dqlite leader replicates state to a voting member in each of the other two instances.
```

Controller high availability is the ability to keep serving Juju API requests after a controller instance fails. The controller database must retain quorum, and clients and agents must still be able to reach the {ref}`controller API <controller-api-addresses>`.

The number of application units is not the number of voting members. The {ref}`Dqlite database <database>` aims for three voters and three standbys when enough nodes are available. Voters take part in elections, standbys replicate without voting, and spares do not replicate. With three healthy voters, the database can tolerate the loss of one voter.

(controller-database-networking)=
### Controller database networking

Controller database peers exchange Dqlite addresses through the controller charm's `dbcluster` {ref}`peer endpoint <application-endpoint>`, independently of the addresses clients use for the API. On a machine cloud that supports {ref}`space bindings <spaces-as-constraints-and-bindings>`, a `dbcluster` binding lets the charm use an address from that space when it cannot otherwise choose a unique address. On Kubernetes, database peers use per-pod DNS through a headless Service, not the shared API Service.

(single-instance-controller-workers)=
### Single-instance controller workers

For jobs assigned to a single controller instance, such as {ref}`machine provisioning <machine>`, Juju uses a lease per model to choose the replica that runs the job.

(controller-access-levels)=
## Controller access levels

Controller access applies to one controller. The two levels, in increasing order, are `login` and `superuser`. Bootstrap grants the initial local `admin` user superuser access and a separate {ref}`model admin grant <model-admin-access>` on the controller model. Adding a local user grants controller login access.

(controller-login-access)=
### Controller `login` access

A user with `login` may sign in to the controller and read the port and public host key for its {ref}`SSH jump server <ssh-server>`. That information alone does not grant authorization for a target SSH session. The user must be a {ref}`model admin <model-admin-access>` on the destination model or a {ref}`controller superuser <controller-superuser-access>`, and present a key registered for that user on that model.

Controller login access does not grant {ref}`model access <model-access-levels>`. By default, signing in to a model requires both controller and model access, unless the user is a controller superuser. Setting {ref}`allow-model-access <controller-config-allow-model-access>` at bootstrap lets a user with model access sign in to that model without a controller grant. It does not grant access to another model or to the controller endpoint.

(controller-superuser-access)=
### Controller `superuser` access

A controller superuser can administer the controller, including {ref}`adding users <adding-a-local-user>` and {ref}`changing controller access <changing-controller-access>`. See {ref}`model access levels <model-access-levels>` for how this role applies to model administration.

(bootstrapping-a-controller)=
## Bootstrapping a controller

```{ibnote}
See also: {ref}`Juju CLI | Bootstrap a controller <bootstrap-a-controller>`, {ref}`Terraform Provider for Juju | Bootstrap a controller <tfjuju:bootstrap-a-controller>`
```

Bootstrapping a controller sets up a new control plane on a cloud. It requires a cloud definition, a valid region where applicable, and permission to allocate the cloud resources using any {ref}`credentials <credential>` the cloud requires. It does not require access to an existing controller.

On a machine cloud, Juju provisions or takes up an instance for the controller software. On Kubernetes, it creates a namespace, a Service and a controller StatefulSet on an existing cluster. After allocating the infrastructure, Juju records the {ref}`controller model <controller-architecture>` before creating the `controller` application and its first unit in that model.

Bootstrap accepts one-time settings separately from persistent controller configuration. For example, the bootstrap timeout limits how long the client waits for bootstrap. You can also set {ref}`configuration for the controller model <list-of-model-configuration-keys>` and defaults for new models on the cloud. For bootstrap and controller configuration, regional values override cloud-wide values, and explicitly supplied values override inherited ones.

(inspecting-a-controller)=
## Inspecting a controller

```{ibnote}
See also: {ref}`Juju CLI | View details about a controller <view-details-about-a-controller>`
```

Inspecting a controller can show two different versions: the version of the API server that handled the request, and the controller model's configured agent version. A signed-in user can query the first, which only describes the responding replica. The configured version is the rollout target, not proof that every replica runs it.

The controller-wide inventory of models requires {ref}`controller superuser access <controller-superuser-access>`. Other users can list the models visible to their own account.

(configuring-a-controller)=
## Configuring a controller

```{ibnote}
See also: {ref}`Juju CLI | Configure a controller <configure-a-controller>`, {ref}`Terraform Provider for Juju | Configure a controller <tfjuju:configure-a-controller>`
```

Configuring a controller changes {ref}`configuration for the control plane as a whole <list-of-controller-configuration-keys>`. This is separate from the {ref}`controller model's configuration <list-of-model-configuration-keys>` and the {ref}`controller application's charm configuration <application-configuration>`.

Reading returns the stored controller configuration with defaults filled in. Updates affect only the supplied keys. Juju rejects unknown keys and keys that cannot be changed after bootstrap.

On Kubernetes, the {ref}`caas-image-repo <controller-config-caas-image-repo>` configuration key allows updating the credentials to an existing private image repository. It does not allow changing the repository or switching between public and private access.

**Who can do this:** A signed-in controller user can read the configuration. A {ref}`controller superuser <controller-superuser-access>` can change it.

(managing-constraints-for-a-controller)=
## Managing constraints for a controller

```{ibnote}
See also: {ref}`Juju CLI | Manage constraints for a controller <manage-constraints-for-a-controller>`
```

A controller can have {ref}`constraints <constraint>` at three scopes:

- **Bootstrap constraints** control allocation of the first controller machine or pod. Juju combines them with the model constraints supplied at bootstrap. A bootstrap value takes precedence over a model value for the same key.
- **Controller model constraints** provide defaults for provisioning in that model. On machine clouds, Juju saves the supplied model constraints separately at bootstrap. On Kubernetes, the supplied values affect bootstrap allocation but do not set model defaults.
- **Controller application constraints** apply to the `controller` application. Juju seeds them from the effective bootstrap constraints. On machine clouds, new controller units use the application constraints, which take precedence over model constraints for the same key. On Kubernetes, new replicas use the controller StatefulSet's pod template.

(changing-controller-access)=
## Changing controller access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's controller access <change-a-users-controller-access>`
```

Changing controller access raises or lowers a user's {ref}`controller access level <controller-access-levels>` or removes the grant. Granting a level the user already holds or exceeds is rejected. Revoking superuser access leaves login access; revoking login access removes the controller grant.

**Who can do this:** A signed-in user can look up their own grant. A {ref}`controller superuser <controller-superuser-access>` can look up and change grants for other users.

(connecting-to-a-controller)=
## Connecting to a controller

```{ibnote}
See also: {ref}`Juju CLI | Register a controller <register-a-controller>`, {ref}`Juju CLI | Activate a local user <activate-a-local-user>`
```

Connecting to a controller requires a reachable {ref}`API endpoint <controller-api-addresses>` and a user who can sign in. The controller identifies itself by UUID; a client can save the connection under a local name without changing that identity or granting permissions. A local user's invitation is for an existing account: redeeming it sets that user's password and consumes the invitation, without granting model access.

(scaling-a-controller)=
## Scaling a controller

```{ibnote}
See also: {ref}`Juju CLI | Make a controller highly available <make-a-controller-highly-available>`, {ref}`Terraform Provider for Juju | Enable controller high availability <tfjuju:enable-controller-high-availability>`
```

Scaling a controller changes the number of units of the `controller` application in its controller model. This is {ref}`horizontal scaling <scaling>`. On machine clouds, Juju adds or removes individual controller units. On Kubernetes, the operation sets the desired replica count, which cannot be zero. Juju does not set a controller-specific maximum for the unit count; cloud limits still apply.

Adding replicas can improve {ref}`controller high availability <controller-ha>`: additional instances can serve the API after a failure, and additional Dqlite voters can let the database tolerate a failure. A new replica contributes to quorum only after it joins the database cluster as a voter. Vertical scaling changes the resources of a replica without adding one.

(collecting-controller-metrics)=
## Collecting controller metrics

```{ibnote}
See also: {ref}`Juju CLI | Collect metrics about a controller <collect-metrics-about-a-controller>`
```

Controller metrics are available at `/introspection/metrics` on the controller's HTTPS API. A request returns Prometheus metrics from the responding process. Manual collection requires a signed-in user with {ref}`controller superuser access <controller-superuser-access>` or at least {ref}`read access <model-read-access>` to the controller model. The controller charm can also advertise scrape targets through its `metrics-endpoint` integration.

(upgrading-a-controller)=
## Upgrading a controller

```{ibnote}
See also: {ref}`Juju CLI | Upgrade a controller <upgrade-a-controller>`
```

Upgrading a controller changes the Juju version that manages its models. There are two paths: updating the existing controller in place, or moving the workload models to a new controller. An in-place upgrade can install a later patch with the same major and minor version. It cannot downgrade or move to another release line. A new controller must be able to import the workload models' export format.

An in-place upgrade targets the controller model. By default, Juju looks for the latest patch on the current agent stream. Preflight requires at least one node report. It checks that each reported version is at least as recent as the current target and that the new target has a binary for each reported architecture. A dry run performs preflight without starting a rollout. A change block can still refuse the upgrade.

Juju writes the controller model's target before the controller-wide target, so an error writing the latter can leave the model target changed. In-place upgrades roll out asynchronously; an accepted request does not establish completion. The upgrade operation does not cancel a rollout or upgrade workload models.

**Who can do this:** A {ref}`controller superuser <controller-superuser-access>` or a user with at least {ref}`model write access <model-write-access>` to the controller model can request an in-place upgrade through the API.

(backing-up-a-controller)=
## Backing up a controller

```{ibnote}
See also: {ref}`Juju CLI | Back up a controller <back-up-a-controller>`
```

Backing up a controller, whether on a machine or Kubernetes cloud, creates an archive of the controller database and all model databases, including the controller model's. It also contains referenced blobs and selected controller files. Storage records in the archive do not include the contents of cloud or workload volumes.

Juju exports each database in a separate transaction, not in a controller-wide snapshot. A quiet window without model creation, removal or upgrades reduces the risk of capturing related state at different points. A lease prevents concurrent archive creation; Juju attempts to release it before streaming the archive to the client. There is no later download.

**Who can do this:** A {ref}`controller superuser <controller-superuser-access>`.

(recovering-a-controller)=
## Recovering a controller

```{ibnote}
See also: {ref}`Juju CLI | Recover a controller <recover-a-controller>`
```

Controller recovery has the following requirements, effects, and limitations:

- **Restored state**: Juju restores the archived controller and model databases onto a replacement machine or into a replacement Kubernetes namespace, keeping the archived controller identity. Juju validates the archive before allocation and verifies it again on the replacement before restoring it.
- **Kubernetes backup source**: Recovery bootstraps `controller-0`. Juju rejects backups taken from any Kubernetes controller unit other than `controller/0`, such as `controller/2`, before creating the replacement namespace. Scaling down a highly available controller can leave a unit other than `controller/0` as the sole replica.
- **Kubernetes storage**: The replacement controller volume defaults to 20 GiB unless the backup records a `root-disk` constraint. Recovery fails if the archive exceeds the volume's capacity. The volume also needs room for the unpacked data.
- **Kubernetes cluster**: Kubernetes recovery requires the original cluster and the same certificate authority (CA). Juju keeps the archived cloud endpoint, region, and CA in the restored controller database. The local cloud definition used to provision the replacement does not replace those values.
- **Admin access**: The archived `admin` account must have {ref}`controller login access or higher <controller-login-access>`. Recovery re-enables authentication if `admin` was disabled on the source controller, but it does not grant missing access. Setting the recovery password clears any pending registration code for `admin`. Pending codes for other users remain usable.
- **Cloud credentials**: If the controller model has an archived cloud credential and recovery supplies a replacement, Juju keeps the credential's UUID and owner. It validates the replacement authentication type against the cloud, replaces the authentication type and attributes, and clears the revoked and invalid flags. Any other model sharing that credential uses the updated credential too.
- **Machine SSH host keys**: Juju clears the archived SSH host keys for the controller machine so it can accept the replacement machine's new keys when the controller starts.
- **Agent reconnection**: Existing Juju agents need to be reconnected manually.

(destroying-a-controller)=
## Destroying a controller

```{ibnote}
See also: {ref}`Juju CLI | Destroy a controller <destroy-a-controller>`, {ref}`Terraform Provider for Juju | Remove a controller <tfjuju:remove-a-controller>`
```

```{ggarch}
:file: ../juju.ggarch
:view: controller-teardown-storage
:caption: Juju applies the release-or-destroy choice to workload models. It schedules removal of the controller model and destruction of its storage only after the workload models are gone.
:alt: The user requests destruction through a client. The controller marks itself for removal and schedules removal of workload models with the requested storage choice. Once the workload models are gone, it schedules removal of the controller model with storage destruction.
```

Destroying a controller takes its control plane out of service and removes the controller model. Infrastructure cleanup depends on the cloud. On a manual cloud, Juju stops the controller agent and leaves the host in place.

The destruction request goes through the controller model. If an activated workload model is still present, even if it is empty, the request must include removal of workload models. Command blocks can refuse the operation even when it is forced.

For workload models with persistent storage, the requester can ask Juju to release that storage from its management or destroy it. This choice does not protect storage in the controller model: orderly teardown requests its destruction after removing workload models.

Juju marks the controller for removal before scheduling workload models for removal individually. An error can leave removal under way without all models scheduled; it establishes neither rollback nor complete cleanup.

**Who can do this:** A {ref}`controller superuser <controller-superuser-access>`.
