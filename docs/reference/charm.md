---
myst:
  html_meta:
    description: "Juju charm reference: identify a charm by source, revision and channel, and understand how Juju registers, deploys, inspects, updates and removes charm revisions."
---

(charm)=
# Charm

```{ibnote}
See also: {ref}`Juju CLI | Manage charms <manage-charms>`, {ref}`Terraform Provider for Juju | Manage charms <tfjuju:manage-charms>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Charm on a unit
:caption: A charm supplies the code Juju runs to manage an application. On this unit, the unit agent runs that code to operate a separately supplied workload.
:alt: The unit agent runs the charm, which operates the workload. The charm and workload are shown as separate parts.
```

In Juju, a charm is a {ref}`package of code and metadata <charm-anatomy>` that Juju uses to {ref}`deploy <deploying-a-charm>` and operate an {ref}`application <application>`. The application runs as {ref}`units <unit>`, each with a {ref}`unit agent <unit-agent>` that runs the charm's code. That code can manage a separately supplied workload, such as a database service packaged as a container image.

The charm code an application uses comes from its selected {ref}`charm revision <charm-revision>`. For a revision from [Charmhub](https://charmhub.io/), the application's tracked {ref}`channel <charm-channel>` tells Juju where to look for a replacement. When Juju selects a replacement, the application can report the new revision {ref}`before its units adopt it <changing-a-deployed-charm>`.

(charm-anatomy)=
## Charm anatomy

A charm archive contains the code and metadata Juju uses to manage the application. The source of the workload software depends on the charm. For example, a {ref}`sidecar charm <sidecar-charm>` names an image resource for each workload container in its metadata. Juju uses those images to create the workload containers alongside the charm's own container.

(charm-url)=
### Charm URL

A charm URL identifies the source, reference name and revision of a charm recorded in a {ref}`model <model>`. A URL can also carry the architecture. For example, `ch:amd64/postgresql-365` names Charmhub revision `365` of `postgresql` on `amd64`. A URL starting with `local:` names a locally uploaded charm in the model.

(charm-revision)=
### Charm revision

A charm revision is the number assigned to a version of a charm. For a Charmhub charm, Charmhub assigns the revision when the author uploads it. For a local archive uploaded directly to a model, the {ref}`controller <controller>` assigns the next revision for that charm name in the model.

The revision number identifies the charm package, not the version of the workload it operates. The controller assigns the local revision independently of any revision embedded in the archive.

Charmhub publishes revisions by releasing them into a {ref}`channel <charm-channel>`.

(charm-channel)=
### Charm channel

A charm channel groups Charmhub releases under a track and risk, with an optional branch: `<track>/<risk>[/<branch>]`. For example, `3/stable` is the stable risk of track `3`.

The application's tracked channel and its selected revision are separate. A channel can receive another release without changing the revision the application uses.

(charm-channel-track)=
#### Track

A track groups related releases of a charm, such as releases for a major version of the workload.

(charm-channel-track-guardrail)=
##### Track guardrail

A charm author can ask Charmhub to set a track guardrail. When a charm has a guardrail, new track names must match its pattern.

#### Risk

The risk names, from most to least stable, are `stable`, `candidate`, `beta` and `edge`.

#### Branch
The `<branch>` is an optional subdivision of a channel for short-lived releases such as fixes or experiments. The full name of a branch includes its track and risk.

(charm-taxonomy)=
## Charm taxonomy

(charm-taxonomy-by-substrate)=
### By substrate

(kubernetes-charm)=
#### Kubernetes charm

A **Kubernetes charm** is a charm designed to run on a resource from a Kubernetes cloud -- i.e., in a container in a pod.

Example Kubernetes charms:

- [Discourse K8s](https://charmhub.io/discourse-k8s)
- [Zinc K8s](https://charmhub.io/zinc-k8s)
- [Postgresql K8s](https://charmhub.io/postgresql-k8s)

(machine-charm)=
#### Machine charm

A **machine charm** is a charm designed to run on a resource from a machine cloud -- i.e., a bare metal machine, a virtual machine, or a system container.

Example machine charms:
- [Ubuntu](https://charmhub.io/ubuntu)
- [Vault](https://charmhub.io/vault)
- [Rsyslog](https://charmhub.io/rsyslog)

(infrastructure-agnostic-charm)=
#### Infrastructure-agnostic charm

While charms are still very much either for {ref}`Kubernetes <kubernetes-charm>` or {ref}`machines <machine-charm>`, some {ref}`workloadless <workloadless-charm>` charms are in fact infrastructure-agnostic and can be deployed on both.

```{note}
That is because most of the difference between a machine charm and a Kubernetes charm comes from how the charm handles the workload. So, if a charm does not have a workload, and its metadata does not stipulate Kubernetes, and the charm does not do anything that would only make sense on machines / Kubernetes, it can run perfectly fine on both machines and Kubernetes -- the details of the deployment will differ (the charm will be deployed on a machine vs. a container in a pod), but the deployment will be successful. Example workloadless charms that are cloud-agnostic: [Azure Storage Integrator](https://charmhub.io/azure-storage-integrator).
```

(charm-taxonomy-by-function)=
### By function

While charms are fundamentally about codifying operations for a given workload, some have a slightly different function.

(workloadless-charm)=
#### Workloadless charm

A **workloadless charm** is a charm that does not run any workload locally.

Because of their nature, workloadless charms are often {ref}`infrastructure-agnostic <infrastructure-agnostic-charm>`.

Examples:

- [Data Integrator](https://charmhub.io/data-integrator)

(configurator-charm)=
#### Configurator charm

A **configurator charm** is a {ref}`workloadless charm <workloadless-charm>` that configures another charm, once they're integrated.

Examples:

- [Canonical Observability Stack Proxy](https://charmhub.io/cos-proxy)
- [Prometheus Scrape Config (K8s)](https://charmhub.io/prometheus-scrape-config-k8s)

(proxy-charm)=
#### Proxy charm

A **proxy charm** is a {ref}`configurator charm <configurator-charm>` where the configuration is about how to interact with a non-charmed workload.

Examples:

- [Parca Scrape Target](https://charmhub.io/parca-scrape-target)

(integrator-charm)=
#### Integrator charm

An **integrator charm** is a {ref}`proxy charm <proxy-charm>` where the non-charmed workload is some {ref}`cloud <cloud>`-related functionality.

Examples:

- [AWS-Integrator](https://charmhub.io/aws-integrator)
- [VMware vSphere Integrator](https://charmhub.io/vsphere-integrator)

(charm-taxonomy-by-role)=
### By role

(principal-charm)=
#### Principal charm

In {ref}`machine charms <machine-charm>`, a principal charm is any charm that is not a subordinate and so can have a {ref}`subordinate <subordinate-charm>` related to it. Its units are {ref}`principal units <principal-and-subordinate-units>`.

(subordinate-charm)=
#### Subordinate charm

In {ref}`machine charms <machine-charm>`, a **subordinate charm** is a charm designed to be deployed adjacent to another charm and to augment the functionality of that charm, known as its {ref}`principal <principal-charm>`.

When a subordinate charm is deployed, no units are created. A subordinate unit is created when a principal unit {ref}`enters scope of a relation <principal-and-subordinate-units>` with the subordinate application; the principal does not need to have had a subordinate beforehand.

Examples:
- [Telegraf](https://charmhub.io/telegraf)
- [Canonical Livepatch](https://charmhub.io/canonical-livepatch)
- [Nrpe](https://charmhub.io/nrpe)

(charm-taxonomy-by-architecture)=
### By architecture

(sidecar-charm)=
#### Sidecar charm

> This is the state-of-the-art way to develop Kubernetes charms. Both [Charmcraft](https://canonical-charmcraft.readthedocs-hosted.com/) and [Ops](https://ops.readthedocs.io/) are designed to produce *sidecar* Kubernetes charms, where the way these charms manage the workload across their respective container boundaries is through [Pebble](https://documentation.ubuntu.com/pebble/).

In {ref}`Kubernetes charms <kubernetes-charm>`, a **sidecar charm** is a {ref}`Kubernetes charm <kubernetes-charm>` designed to be placed in a container that is in the same pod as container where the workload is, following the [sidecar pattern](https://www.learncloudnative.com/blog/2020-09-30-sidecar-container). As in Juju a Kubernetes pod corresponds to a unit, that means that there is an operator inside each unit of the workload.

Examples:

- [Traefik k8s](https://charmhub.io/traefik-k8s)

(podspec-charm)=
#### Podspec charm

> No longer supported starting with Juju 4.

In {ref}`Kubernetes charms <kubernetes-charm>`, a **podspec** charm is a {ref}`Kubernetes charm <kubernetes-charm>` designed to create and manage Kubernetes resources that are used by other charms or applications running on the cloud. As this pattern was difficult to implement correctly and also sidestepped Juju's model (the resources created by a podspec charm were not under Juju's control), this pattern has been dropped in favor of {ref}`sidecar charms <sidecar-charm>`.

(charm-taxonomy-by-generation)=
### By generation

Charm development has been going on for years, so naturally many attempts have been made at making the development easier. The 'raw' API Juju exposes can be interacted with directly, but most people will want to use (at least) the Bash scripts that come by default with every charm deployment, that is, {ref}`'hook commands' (or 'hook tools') <hook-command>`. If your charm only uses those, then you're writing a 'bare' charm. If you would prefer to use a higher-level, object-oriented Python library to interact with the Juju model, then you should be using [Ops](https://ops.readthedocs.io/en/latest/). There exists another Python framework that also wraps the hook tools but offers a different (less OOP, less idiomatic) interface, called `reactive`. This framework is deprecated and no longer maintained; it is mentioned here only for historical reasons.

(ops-charm)=
#### Ops charm

> This is the state-of-the-art way to develop a charm.

An **Ops charm** is a charm developed using the [Ops](https://ops.readthedocs.io/) (operator) framework.

Examples:
- [LXD](https://charmhub.io/lxd)
- [Discourse K8s](https://charmhub.io/discourse-k8s)
- [Zinc K8s](https://charmhub.io/zinc-k8s)
- [Postgresql K8s](https://charmhub.io/postgresql-k8s)

(12-factor-app-charm)=
#### 12-Factor app charm

A **12-Factor app charm** is a charm that has been created using certain coordinated pairs of [Rockcraft](https://documentation.ubuntu.com/rockcraft/en/latest/index.html) and [Charmcraft](https://canonical-charmcraft.readthedocs-hosted.com/en/stable/) profiles designed to give you most of the content you will need to generate a [rock](https://documentation.ubuntu.com/rockcraft/en/latest/explanation/rocks/) for a charm, and then the charm itself, for a particular type of workload (e.g., an application developed with Flask).

When you initialise a rock with a 12-Factor-app-charm-geared profile, the initialisation will generate all the basic structure and content you'll need for the rock, including a [`rockcraft.yaml`](https://canonical-rockcraft.readthedocs-hosted.com/en/latest/reference/rockcraft.yaml/#) file pre-populated with an extension matching the profile. Similarly, when you initialise a charm with a 12-Factor-app-charm-geared profile, that will generate all the basic structure content you'll need for the charm, including a `charmcraft.yaml` pre-populated with an extension matching the profile as well as a `src/charm.py` pre-loaded with a library (`paas_charm`) with constructs matching the profile and the extension.

```{ibnote}
See more:

 - [Charmcraft | Write your first Kubernetes charm for a Django app](https://documentation.ubuntu.com/charmcraft/stable/tutorial/kubernetes-charm-django/)
 - [Charmcraft | Write your first Kubernetes charm for a FastAPI app](https://documentation.ubuntu.com/charmcraft/stable/tutorial/kubernetes-charm-fastapi/)
 - [Charmcraft | Write your first Kubernetes charm for a Flask app](https://documentation.ubuntu.com/charmcraft/stable/tutorial/kubernetes-charm-flask/)
 - [Charmcraft | Write your first Kubernetes charm for a Go app](https://documentation.ubuntu.com/charmcraft/stable/tutorial/kubernetes-charm-go/)
```

(reactive-charm)=
#### Reactive charm
> Superseded by {ref}`Ops <ops-charm>`.

A **Reactive charm** is a charm developed using the [Reactive](https://charmsreactive.readthedocs.io/en/latest/) framework.

Examples:
- [Prometheus2](https://charmhub.io/prometheus2) (obsolete; replaced by [Prometheus K8s](https://charmhub.io/prometheus-k8s))
- [Telegraf](https://charmhub.io/telegraf)
- [Canonical Livepatch](https://charmhub.io/canonical-livepatch) (no longer maintained)

(bare-charm)=
#### Bare charm
> Superseded by {ref}`Ops <ops-charm>`.

A **bare charm** is a charm developed without the help of a framework, with all the {ref}`hook <hook>` invocations being coded manually (which is why such charms are sometimes also called 'hooks-based' or 'hooks-only').

Examples:

- [this tiny bash charm](https://charmhub.io/tiny-bash), ideal for educational purposes
- [Mediawiki](https://charmhub.io/mediawiki)
- [Nrpe](https://charmhub.io/nrpe)

(charm-archive-availability)=
## Charm archive availability

```{ggarch}
:file: ../juju.ggarch
:view: Downloading a Charmhub charm
:caption: Juju can record a Charmhub revision before its archive is ready. Here, the controller records the revision and its metadata. After an application selects the revision, the controller downloads the archive and marks it available in the model.
:alt: Charmhub returns the revision and metadata to the controller. The controller records them, then fetches the archive after selection and marks it available.
```

Juju can read the stored metadata of a Charmhub revision while its archive is still pending. When an application selects a pending revision, Juju fetches its archive in the background. The revision is available for use after that download succeeds and Juju stores the archive.

(registering-a-charm)=
## Registering a charm in a model

A client can register a charm in the model without creating an application. Uploading a local charm stores the archive, {ref}`assigns a revision <charm-revision>`, and returns its local charm URL.

A client can also register a Charmhub charm. The request names a base, and Juju returns the resolved origin after recording the revision's metadata. A registered revision can still be {ref}`waiting for its archive <charm-archive-availability>`.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`, or a {ref}`controller superuser <user-access-controller-superuser>`.

(deploying-a-charm)=
## Deploying a charm

```{ibnote}
See also: {ref}`Juju CLI | Deploy a charm <deploy-a-charm>`, {ref}`Terraform Provider for Juju | Deploy a Charmhub charm <tfjuju:deploy-a-charm>`
```

Deploying a charm creates an {ref}`application <application>` with a selected charm revision. For a local charm, the selection can use the URL returned by an upload or the URL of a revision already recorded in the target model.

For a Charmhub charm, Juju resolves the name for the requested channel, {ref}`base <machine-base>` and architecture. The request can name a specific revision. If the request omits the channel, Juju asks for `stable`; the track can come from Charmhub's resolution. Juju records the application's tracked channel separately from its selected revision. The selected revision's archive can still be {ref}`pending <charm-archive-availability>`.

Juju refuses direct deployment of its controller charm. It also refuses a charm that requires a newer Juju version than the controller's. If the charm's declared feature requirements aren't met, a client can request an override for the unsupported features.

For deployment from Charmhub, Juju refuses a charm that declares workload containers on a machine model unless the client requests an override for the mismatch. The override does not make workload containers run there. On a Kubernetes model, a principal charm that declares no containers produces a warning rather than a refusal for that reason.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(listing-recorded-charms)=
## Listing recorded charms

The charm list returns recorded URLs in the model, including records that are not assigned to an application. A client can filter the list by exact charm reference names. An unmatched name adds no URLs to the result.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>`.

(inspecting-a-deployed-charm)=
## Inspecting a deployed charm

```{ibnote}
See also: {ref}`Juju CLI | Inspect a deployed charm <inspect-a-deployed-charm>`
```

Model status shows an application's name and the charm it uses. Status can also include a candidate Charmhub revision. Juju matches the charm's name and architecture to a pending revision that no application has selected. The candidate need not be newer or be in the application's tracked channel.

An API client can retrieve an application's selected charm URL and origin by application name. To inspect a known revision instead, the client can query `Charms.CharmInfo` with its exact {ref}`charm URL <charm-url>`. The result includes the revision's metadata, such as its declared {ref}`storage names <storage-names-and-instance-ids>`, before any storage instances exist. Juju reports a missing application or revision as not found.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>`.

(changing-a-deployed-charm)=
## Updating a deployed charm

```{ibnote}
See also: {ref}`Juju CLI | Update a charm <update-a-charm>`, {ref}`Terraform Provider for Juju | Update a charm <tfjuju:update-a-charm>`
```

Changing the charm selects a replacement for the existing application. When the current and requested {ref}`bases <machine-base>` are known, the controller rejects an incompatible base change unless the client asks it to override that check. The override does not skip the checks for relations or storage:

- The replacement must keep the endpoints used by existing {ref}`relations <relation>`, with the same role and interface. An endpoint cannot narrow its scope from global to container or impose a positive limit below the number of existing relations on that endpoint.
- On Kubernetes, the replacement must keep the charm's storage definitions unchanged. On machines, Juju checks changes to the replacement's storage definitions against the existing ones before reconciling the application's {ref}`storage directives <storage-directive>`.

Juju retains stored application configuration values that the replacement charm accepts. An option with the same name can drop its old value if the new definition does not accept that value.

A successful change records the application's selected charm. The application can show the new revision while some units still use the previous one. When controller status reports such a unit, its own charm URL identifies the revision it uses.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(removing-unused-charm-revisions)=
## Removing unused charm revisions

```{ibnote}
See also: {ref}`Juju CLI | Remove a charm or bundle <remove-a-charm-bundle>`
```

Juju attempts to remove unused charm records when an application is removed or when an application and its units move off a previous revision. An application or unit that still refers to the revision keeps its record in the model. Scheduled cleanup also waits for references to the charm's resources to clear. An old {ref}`charm URL <listing-recorded-charms>` can therefore remain in the model after an application is removed or updated.

This cleanup affects the record in the model. The release published on Charmhub is unchanged.

(declaring-relation-endpoints)=
## Declaring relation endpoints

A charm declares named endpoints under `provides`, `requires` or `peers` in its metadata. An endpoint can specify an interface name directly or a mapping with `interface` and attributes such as `scope` and `limit`. Without an explicit scope it is global; without a positive limit it does not impose a relation count limit. A subordinate charm must declare at least one container-scoped `requires` endpoint. Juju supplies the {ref}`implicit juju-info endpoint <the-implicit-juju-info-relation-endpoint>` separately.

A declaration can support {ref}`endpoint matching <matching-relation-endpoints>` without creating a pair. A {ref}`peer declaration <creating-peer-relations>` takes effect at application creation.
