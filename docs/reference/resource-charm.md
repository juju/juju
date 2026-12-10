---
myst:
  html_meta:
    description: "How Juju selects, updates and reports file and OCI image resources for an application, and what a charm hook receives."
---

(resource-charm)=
(charm-resource)=
# Charm resource

```{ibnote}
See also: {ref}`Juju CLI | Manage charm resources <manage-charm-resources>`, {ref}`Terraform Provider for Juju | Manage charm resources <tfjuju:manage-charm-resources>`
```

```{ggarch}
:file: ../juju.ggarch
:view: e24-resource-selection
:caption: A charm declares a resource by name, and Juju selects its content for each application. Here, the charm declares a file resource named rules, and the application has a version selected for that name.
:alt: A charm declares the charm resource rules, which is selected for an application.
```

In Juju, a charm resource is a separately supplied input that a {ref}`charm <charm>` declares by name. Juju selects its content for each {ref}`application <application>`, so the same charm can use different resource content in different applications.

A resource can supply {ref}`a file or the details of an OCI image <charm-resource-names-and-types>`. The application's selection and the version a {ref}`unit <unit>` has fetched are {ref}`reported separately <listing-charm-resources>`.

(charm-resource-names-and-types)=
## Charm resource names and types

A charm declares the resource's name and type. The name identifies what to supply or retrieve. The type determines what the resource contains:

| Type | Content |
| --- | --- |
| `file` | The bytes of a file, such as a rules file or a data archive. |
| `oci-image` | An image reference and any credentials for pulling it from an OCI registry. The resource points to the image; it does not contain its layers. |

(supplying-charm-resources-at-deployment)=
## Supplying charm resources at deployment

```{ibnote}
See also: {ref}`Juju CLI | Supply charm resources at deployment <supply-charm-resources-at-deployment>`, [Terraform Provider for Juju | Specify the resources to be deployed with a charm](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-charm-resources/#specify-the-resources-to-be-deployed-with-a-charm)
```

Supplying a resource at deployment selects its initial content for the new application. When a client deploys from Charmhub without overriding a resource, Juju uses the resource revision released with the selected charm revision if there is one. Otherwise, Juju asks Charmhub to resolve a revision. A client can request a different Charmhub revision or supply its own content for a declared name.

Juju can create the application before a client uploads its override for a Charmhub charm. If the upload fails, the application can exist without that content. When deploying a local charm, Juju can record a file resource without its bytes; a hook cannot retrieve that file until the content is supplied. On Kubernetes, Juju needs the declared OCI image details to prepare the workload's containers.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(charm-resources-in-use-by-a-unit)=
(listing-charm-resources)=
## Listing charm resources

```{ibnote}
See also: {ref}`Juju CLI | Find out the resources available for a charm <find-out-the-resources-available-for-a-charm>`, {ref}`Juju CLI | View the resources deployed with a charm <view-the-resources-deployed-with-a-charm>`, {ref}`Juju CLI | List a unit's resources <list-a-units-resources>`
```

Listing a charm's resources on Charmhub returns the resource revisions available for a charm channel. It does not report what an application has selected.

Listing an application's resources returns its selections, the last candidate revisions Juju learned from periodic Charmhub checks, and recorded unit versions. A unit's report pairs the application's resource list with the versions recorded for that unit. An application resource can appear without a unit version, and a recorded unit version can appear without a matching application selection. Recorded versions can differ between units or lag behind the application's selection.

A unit record shows a download, not what the workload uses. For example, Kubernetes can use an OCI image without a corresponding unit download record. A {ref}`SAAS application <saas-application>` has no list of charm resources in the consuming model.

**Who can do this:** A user signed in to the model can list application resources. Querying Charmhub through the model requires at least {ref}`model read access <model-read-access>`.

(attaching-a-charm-resource)=
## Attaching a charm resource

```{ibnote}
See also: {ref}`Juju CLI | Attach a charm resource <attach-a-charm-resource>`
```

Attaching a resource replaces the content selected for a resource name on an existing application. For an uploaded file, the filename extension must match the final extension of the declared resource path.

Juju can select the replacement before it finishes validating and storing its content. If the upload fails after the selection changes, the application can be left with a selection whose content is unavailable. A successful upload can schedule an `upgrade-charm` hook without changing the charm revision; the new selection does not mean that each unit has fetched it.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` or a {ref}`controller superuser <controller-superuser-access>`. A model change block prevents the upload.

(refreshing-charm-resources)=
## Refreshing charm resources

```{ibnote}
See also: {ref}`Juju CLI | Select a Charmhub resource revision <select-a-charmhub-resource-revision>`
```

Refreshing can change an application's resource selection without changing its Charmhub charm revision. A client can replace a user-supplied upload by requesting a published resource revision for that Charmhub charm. Juju applies the new selection when the refresh succeeds, not when the client prepares or uploads it.

If the destination charm no longer declares a resource, Juju detaches it from the application. An earlier version can remain associated with a unit after this change; Juju does not remove a resource record while it is still referenced.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(reading-a-charm-resource-from-a-hook)=
## Reading a charm resource from a hook

```{ggarch}
:file: ../juju.ggarch
:view: e24-resource-read
:caption: A charm hook reads a resource through its unit agent. In this example, the controller already has the selected file. The unit agent stores it on the unit and returns the pathname to the hook.
:alt: A charm hook requests a file resource from its unit agent. The controller sends the selected file to the agent, which writes it locally and returns its path.
```

A {ref}`hook's resource lookup <hook-command-resource-get>` returns a path on the unit where the {ref}`hook <hook>` runs. For a `file` resource, the path points to the resource file. For an `oci-image` resource, it points to a YAML file with the image details.

Juju first looks for the application's selection for that resource name. If the application has no matching resource, Juju can use the version still recorded for the unit.

Once Juju has identified the resource version, it serves the content from the controller if it is already stored there. If the content is missing:

- For a Charmhub resource, Juju tries to fetch that revision from Charmhub.
- For an uploaded resource, the lookup fails. Juju does not substitute a Charmhub revision.

On Kubernetes, Juju also reads the image details when preparing the workload's containers, without waiting for a hook to request the resource.

**Who can do this:** A charm running in its unit's hook context.
