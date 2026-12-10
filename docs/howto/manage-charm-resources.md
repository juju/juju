---
myst:
  html_meta:
    description: "Learn how to view, deploy, and update charm resources in Juju, including custom resources from local files or non-Charmhub sources."
---

(manage-charm-resources)=
# How to manage charm resources

```{ibnote}
See also: {ref}`charm-resource`
```

When you deploy a charm from Charmhub, Juju selects resource revisions unless you supply overrides. Use this guide to supply or replace resources yourself.

(find-out-the-resources-available-for-a-charm)=
## Find out the resources available for a charm

```{ibnote}
See also: {ref}`listing-charm-resources`
```

To find out what resources are available for a charm on Charmhub, run the `charm-resources` command followed by the name of the charm:

```text
juju charm-resources <charm>
```

The table gives the resource name and revision. If you omit `--channel`, the command queries `stable`.

````{dropdown} Expand to view a sample output for the 'postgresql-k8s' charm

```text
$ juju charm-resources postgresql-k8s
Resource          Revision
postgresql-image  68
```
````

```{ibnote}
See more: {ref}`command-juju-charm-resources`
```

(specify-the-resources-to-be-deployed-with-a-charm)=
(supply-charm-resources-at-deployment)=
## Supply charm resources at deployment

```{ibnote}
See also: {ref}`supplying-charm-resources-at-deployment`
```

To override a resource when deploying, pass `--resource NAME=VALUE`. For a local charm, find `NAME` in the `resources` map in the charm's `metadata.yaml`. Repeat the flag for each resource you want to supply. For a Charmhub charm, `VALUE` can be a published resource revision. To supply a file resource from disk, use its local path.

For example, if the Charmhub charm `juju-qa-test` declares `foo-file` and the file `foo.txt` matches the declared extension, deploy with your file:

```text
juju deploy juju-qa-test --resource foo-file=./foo.txt
```

If deployment reports that it could not upload the file, check whether it created the application. If it did, correct the upload input and {ref}`attach the resource to that application <attach-a-charm-resource>` instead of trying to deploy the same application again.

```{ibnote}
See more: {ref}`command-juju-deploy`
```

(use-an-oci-image-for-a-charm-resource)=
### Use an OCI image for a charm resource

To deploy a local charm on Kubernetes, supply its declared OCI image resources, including when you reuse an uploaded local charm. If you have an image in a `.rock` archive, first [publish the rock to a registry](https://ubuntu.com/containers/rockcraft/docs/1/how-to/crafting/publish-a-rock/) the workload can pull from. Juju needs the image reference, not the path to the archive.

For example, if `demo.charm` declares a resource named `demo-image`, deploy it using a publicly readable image. Replace the example registry and image name with your own:

```text
juju deploy ./demo.charm demo --resource demo-image=registry.example.com/demo:1.0
```

For a private registry, use a local YAML or JSON file for the image reference and pull credentials.

```{warning}
Both formats store pull credentials in plain text. Before adding credentials, set owner-only read and write permissions on the file (for example, `chmod 600 image.yaml`). Keep the file out of version control.
```

In YAML, use `registrypath`:

```yaml
registrypath: registry.example.com/demo:1.0
username: example-user
password: replace-with-your-registry-password
```

In JSON, use `ImageName` for the registry reference:

```json
{
  "ImageName": "registry.example.com/demo:1.0",
  "username": "example-user",
  "password": "replace-with-your-registry-password"
}
```

If you saved the file as `image.yaml`, pass its path:

```text
juju deploy ./demo.charm demo --resource demo-image=./image.yaml
```

```{ibnote}
See more: {ref}`command-juju-deploy`
```

(attach-a-charm-resource)=
## Attach a charm resource

```{ibnote}
See also: {ref}`attaching-a-charm-resource`
```

To upload a replacement for a declared resource on an existing application, pass one `NAME=VALUE` pair after the application name. For a file resource, choose a file whose final extension matches the declared path. For example, to upload another `.txt` file for `foo-file` on `juju-qa-test`:

```text
juju attach-resource juju-qa-test foo-file=./updated-foo.txt
```

If the replacement image is in a `.rock` archive, {ref}`publish it to a registry first <use-an-oci-image-for-a-charm-resource>`. For example, to attach a replacement image from a public registry, substitute your own reference:

```text
juju attach-resource demo demo-image=registry.example.com/demo:1.1
```

For a private registry, {ref}`prepare a YAML or JSON file with the registry details <use-an-oci-image-for-a-charm-resource>`, then pass its path:

```text
juju attach-resource demo demo-image=./image.yaml
```

If the upload fails, fix the cause and rerun the attachment. Do not assume the previous content is still selected.

```{ibnote}
See more: {ref}`command-juju-attach-resource`
```

(select-a-charmhub-resource-revision)=
## Select a Charmhub resource revision

```{ibnote}
See also: {ref}`refreshing-charm-resources`
```

To select a published resource revision for a deployed Charmhub charm, pass `--resource NAME=REVISION` to `juju refresh`. Use the same command to return to Charmhub after uploading your own content. An ordinary refresh leaves an uploaded resource in place when the destination charm still declares it and you omit its override.

To keep the deployed charm revision, pass it with `--revision`. Find it in the `Rev` column of the application table in {ref}`juju status <command-juju-status>`. Without `--revision`, the refresh can also update the charm.

For example, if `juju-qa-test` is running charm revision `7` and you want to select published revision `3` of `foo-file`, run:

```text
juju refresh juju-qa-test --revision 7 --resource foo-file=3
```

When selecting several revisions, pass only the overrides you need: repeating an already-selected Charmhub revision alongside a change can make the refresh fail. Then {ref}`inspect the application and unit records <view-the-resources-deployed-with-a-charm>` to check what changed.

To upload a local file as part of the same refresh, use the local file example in the command reference.

```{ibnote}
See more: {ref}`command-juju-refresh`
```

(view-the-resources-deployed-with-a-charm)=
## View the resources deployed with a charm

```{ibnote}
See also: {ref}`listing-charm-resources`
```

To inspect the resources selected for an application, run `juju resources` with its application name. To compare those selections with the versions recorded for its units, add `--details`:

```text
juju resources demo
juju resources demo --details
```

To see versions recorded for just one unit, pass its name, for example `juju resources demo/0 --details`. Verify the unit name in {ref}`juju status <command-juju-status>` first: the resource command does not check whether the unit exists.

In the `--details` table, compare the unit's recorded `Revision` with the application's `Expected` version. A `-` in the `Revision` column means there is no recorded version to display for that unit and resource.

```{ibnote}
See more: {ref}`command-juju-resources`
```

