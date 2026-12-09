---
myst:
  html_meta:
    description: "Juju controller reference: control plane architecture, database, high availability, and multi-cloud management capabilities."
---

(controller)=
# Controller

```{ibnote}
See also: {ref}`manage-controllers`
```

In software design, a **controller** is an architectural component responsible for managing the flow of data and interactions within a system, and for mediating between different parts of the system. In Juju, it is defined in the same way, with the mention that:

- It is set up via the boostrap process.
- It refers to the initial controller {ref}`unit <unit>` as well as any units added later on (for machine clouds, for the purpose of {ref}`high-availability <high-availability>`) -- each of which includes
    - a {ref}`unit agent <unit-agent>`,
    - [`juju-controller`](https://charmhub.io/juju-controller) charm code, and
    - a {ref}`controller agent <controller-agent>` running, among other things, the Juju API server and an in-process embedded [Dqlite](https://canonical.com/dqlite) {ref}`database <database>`. <p>
- It is responsible for implementing all the changes defined by a Juju {ref}`user <user>` via a Juju client post-bootstrap.
- It stores state in the internal Dqlite {ref}`database <database>`.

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

(changing-controller-access)=
### Changing controller access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's controller access <change-a-users-controller-access>`
```

Changing the grant updates the user's direct access to this controller.

**Who can do this:** A {ref}`controller superuser <controller-superuser-access>`.

(controller-storage)=
## Controller storage

A Juju controller has two basic persistent storage needs: {ref}`database <database>` access and blob storage. By default, Juju will use the filesystem of the controller's supporting infrastructure.

<!-- ADD BACK IN WHEN WE MOVE THOSE VALUES INTO SECRETS.

However, either during bootstrap or later, you can (and, in a production-setting, should!) specify any S3-compatible object store you want (e.g., AWS S3, MicroCeph, MinIO, etc.) using the object-store-related controller configuration keys ({ref}`controller-config-object-store-type`, {ref}`controller-config-object-store-s3-endpoint`, {ref}`controller-config-object-store-s3-static-key`, {ref}`controller-config-object-store-s3-static-secret`, {ref}`controller-config-object-store-s3-static-session`, {ref}`controller-config-object-store-s3-region`).

Also, Juju will apply default S3 policy permissions, but you are free to change them, so long as they satisfy the following as a minimum (at least, during model creation):

```text
{
   "Version" : "2012-10-17",
   "Statement" : [
      {
         "Effect" : "Allow",
         "Action" : [
            "s3:CreateBucket",
            "s3:PutBucketPolicy",
            "s3:PutBucketTagging",
            "s3:PutBucketVersioning",
            "s3:PutBucketObjectLockConfiguration"
         ],
         "Resource" : "arn:aws:s3:::*"
      },
      {
         "Effect" : "Allow",
         "Action" : [
            "s3:ListBucket",
            "s3:ListBucketVersions",
            "s3:ListAllMyBuckets",
            "s3:GetBucketLocation",
            "s3:GetBucketPolicy",
            "s3:GetBucketTagging",
            "s3:GetBucketVersioning",
            "s3:GetBucketObjectLockConfiguration",
            "s3:GetObject",
            "s3:GetObjectLegalHold",
            "s3:GetObjectRetention",
            "s3:PutObject",
            "s3:PutObjectLegalHold",
            "s3:BypassGovernanceRetention",
            "s3:PutObjectRetention",
            "s3:DeleteObject"
         ],
         "Resource" : "arn:aws:s3:::*"
      }
   ]
}
``` -->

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
- **Agent reconnection**: Recovery does not reconnect existing Juju agents automatically. After they reconnect, agents fetch and save the API addresses advertised by the recovered controller.


