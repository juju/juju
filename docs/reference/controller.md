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

Controller access has two levels, from least to most privileged: {ref}`controller login access <user-access-controller-login>` and {ref}`controller superuser access <user-access-controller-superuser>`. Bootstrap grants the initial local `admin` user superuser access and a separate {ref}`model admin grant <user-access-model-admin>` on the controller model. Adding a local user grants controller login access.

(user-access-controller-login)=
### Controller `login` access

A user with `login` may sign in to the controller and read the port and public host key for its {ref}`SSH jump server <ssh-server>`. That information alone does not grant authorization for a target SSH session. The user must be a {ref}`model admin <user-access-model-admin>` on the destination model or a {ref}`controller superuser <user-access-controller-superuser>`, and present a key registered for that user on that model.

Controller login access does not grant {ref}`model access <model-access-levels>`. By default, signing in to a model requires both controller and model access, unless the user is a controller superuser. Setting {ref}`allow-model-access <controller-config-allow-model-access>` at bootstrap lets a user with model access sign in to that model without a controller grant. It does not grant access to another model or to the controller endpoint.

(user-access-controller-superuser)=
### Controller `superuser` access

A controller superuser can administer the controller, including {ref}`adding users <adding-a-local-user>` and {ref}`changing controller access <changing-controller-access>`. A superuser can also administer a model on this controller without a separate model grant.

(changing-controller-access)=
### Changing controller access

```{ibnote}
See also: {ref}`Juju CLI | Change a user's controller access <change-a-users-controller-access>`
```

Changing the grant updates the user's direct access to this controller.

**Who can do this:** A {ref}`controller superuser <user-access-controller-superuser>`.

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



