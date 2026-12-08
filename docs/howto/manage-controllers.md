---
myst:
  html_meta:
    description: "Learn to bootstrap, configure, upgrade, backup, and manage Juju controllers across cloud environments with complete lifecycle management."
---

(manage-controllers)=
# How to manage controllers

```{ibnote}
See also: {ref}`controller`
```

Use these tasks to bootstrap, connect to, operate, or remove a Juju controller. Bootstrapping needs cloud access; operating an existing controller needs the Juju access specified by the task.

(bootstrap-a-controller)=
## Bootstrap a controller

```{ibnote}
See also: {ref}`bootstrapping-a-controller`, {ref}`controller-api-addresses`, {ref}`controller-storage`, {ref}`list-of-supported-clouds`
```

Use the name of a cloud available to your client and choose a name for the new controller. Make sure your client can reach the new controller's API and that your cloud credentials can create its resources. For example, to bootstrap on AWS:

```text
juju bootstrap aws aws-controller
```

By default, the client selects the new controller. For a cloud that is not yet available locally, {ref}`add the cloud <add-a-cloud>` and provide its required credentials first.

On Kubernetes, choose a Service type appropriate for where your clients and workload agents run. On a cluster with a `fast-ssd` StorageClass, for example, bootstrap on `myk8s` with persistent controller storage using that class:

```text
juju bootstrap myk8s production \
  --storage-pool name=controller-pool \
  --storage-pool type=kubernetes \
  --storage-pool storage-class=fast-ssd \
  --config storage-default-filesystem-source=controller-pool
```

```{ibnote}
See more: {ref}`command-juju-bootstrap`
```

````{dropdown} Recommended configuration - Kubernetes
To download the controller images from the public Juju ECR repository instead of the default registry, set {ref}`caas-image-repo <controller-config-caas-image-repo>` at bootstrap:

```text
juju bootstrap mycloud --config caas-image-repo=public.ecr.aws/juju
```
````

````{dropdown} Tips for production - machines
Size the machine for the controller workload. For example, to request at least 50 GB of root disk, two cores and 4 GB of memory on the initial machine:

```text
juju bootstrap aws/us-east-1 mymachinecontroller --bootstrap-constraints "root-disk=50G cores=2 mem=4G"
```

Use {ref}`controller high availability <make-a-controller-highly-available>` to protect against loss of a controller instance; a larger single machine does not do that.
````

````{dropdown} Tips for production - Kubernetes
Use persistent storage and a Service your clients and agents can reach. After bootstrap, you can {ref}`scale the controller <make-a-controller-highly-available>`. If you want to host the controller on a machine cloud instead, you can still {ref}`add a Kubernetes cloud <add-a-cloud>` for workload models.

You can {ref}`back up a Kubernetes controller <back-up-a-controller>`. Plan for high availability separately from backup and recovery.
````

````{dropdown} Tips for troubleshooting - machines
For provisioning or agent startup failures, rerun bootstrap with verbose debugging. If it gets far enough to allocate a machine, `--keep-broken` asks the client to leave it behind for inspection:

```text
juju bootstrap <cloud> <controller> --debug --verbose --keep-broken
```

This skips the client's cleanup attempt; it does not prevent the provider from cleaning up independently. If the machine remains, inspect its logs and account for any resources still allocated.

```{ibnote}
See more: {ref}`view-the-log-files`, {ref}`troubleshoot-your-deployment`
```
````

````{dropdown} Tips for troubleshooting - Kubernetes
If bootstrap leaves a `controller-0` pod, use the namespace reported by bootstrap to inspect the `api-server` container:

```text
kubectl exec -it -n <namespace> controller-0 -c api-server -- bash
```
````

## View all the known controllers

To list the controllers saved on this Juju client, run:

```text
juju controllers
```

The asterisk in the default output marks the current controller. Use `juju controllers --refresh` to ask the client to contact each known controller. If refresh fails for a controller, its entry can still show cached data.

```{ibnote}
See more: {ref}`command-juju-controllers`
```

(view-details-about-a-controller)=
## View details about a controller

```{ibnote}
See also: {ref}`inspecting-a-controller`
```

To inspect a registered controller and the account the client uses to connect, run `show-controller` with the controller's local name:

```text
juju show-controller localhost-controller
```

With no name, the command uses the current controller. It needs a working API connection even though some details come from the client store. The controller-wide model list is included only for a controller superuser.

```{ibnote}
See more: {ref}`command-juju-show-controller`
```

## Switch to a different controller

To switch from one controller to another, use the `switch` command followed by the name of the controller. For example, below we switch to a controller called `localhost-controller-prod`:

```text
juju switch localhost-controller-prod
```

```{ibnote}
See more: {ref}`command-juju-switch`
```

(configure-a-controller)=
## Configure a controller

```{ibnote}
See also: {ref}`configuring-a-controller`, {ref}`configuration`, {ref}`list-of-controller-configuration-keys`

See related: {ref}`configure-a-model`
```

To set a configuration value during bootstrap, pass `--config` with a key-value pair or a configuration file. This example bootstraps the controller `lxd` on `localhost` with a bootstrap timeout of 700 seconds:

```text
juju bootstrap --config bootstrap-timeout=700 localhost lxd
```

On an existing controller, sign in and use `controller-config` to read the current configuration, including defaults:

```text
juju controller-config -c aws
```

To change an updatable configuration key, you must have {ref}`controller superuser access <user-access-controller-superuser>`. This example enables auditing and saves a backup limit of five. The limit applies when the audit writer is created; an existing writer can keep its current limit.

```text
juju controller-config -c aws auditing-enabled=true audit-log-max-backups=5
```

```{ibnote}
See more: {ref}`command-juju-bootstrap`, {ref}`command-juju-controller-config`
```

(manage-constraints-for-a-controller)=
## Manage constraints for a controller

```{ibnote}
See also: {ref}`managing-constraints-for-a-controller`, {ref}`constraint`
```

To size the first controller machine or pod, pass `--bootstrap-constraints` when you {ref}`bootstrap the controller <bootstrap-a-controller>`. On a machine cloud, pass `--constraints` to save provisioning defaults for the controller model at bootstrap. On Kubernetes, set those model defaults after bootstrap.

For an existing controller, {ref}`manage model constraints <manage-constraints-for-a-model>` for the `controller` model, or {ref}`manage application constraints <manage-constraints-for-an-application>` for the `controller` application.

## Share a controller with other users

```{ibnote}
See also: {ref}`user`
```

To give someone access to a private controller, {ref}`add them as a user <add-a-user>` and send them their invitation. Ensure the client can reach an {ref}`API address <controller-api-addresses>` carried in the invitation. Grant access to any models they need separately from controller access.

For an existing public endpoint, send the reachable hostname and port for registration. Registering the endpoint does not give the new user additional permissions.

```{ibnote}
See more: {ref}`register-a-controller`, {ref}`change-a-users-controller-access`, {ref}`change-a-users-model-access`
```

## Manage a controller's connection to the client

Register or unregister a controller to change the connection details saved on this client. To change what people can do on the controller, {ref}`manage controller access <change-a-users-controller-access>` instead.

(register-a-controller)=
### Register a controller

```{ibnote}
See also: {ref}`connecting-to-a-controller`
```

To register using an invitation, {ref}`activate your local user <activate-a-local-user>`.

To register a public controller, make sure your client can reach its API. The CLI uses port `443` unless you supply a port with the hostname. For example:

```text
juju register public-controller.example.com
```

Follow the controller's sign-in prompts. If the public endpoint is already saved on this client, {ref}`sign in using its saved controller name <sign-in-as-a-user>`.

```{ibnote}
See more: {ref}`command-juju-register`
```

(unregister-a-controller)=
### Unregister a controller

To remove knowledge of the controller from the `juju` client, run the `unregister` command followed by the name of the controller. For example:

```text
juju unregister localhost-controller-prod
```

Confirm removal when prompted. This removes saved entries for the controller from this client, not the controller or its users. To use it again from this client, register it again.

```{ibnote}
See more: {ref}`command-juju-unregister`
```

(make-a-controller-highly-available)=
## Make a controller highly available

```{ibnote}
See also: {ref}`scaling-a-controller`, {ref}`controller-database-networking`
```

Use a {ref}`controller superuser <user-access-controller-superuser>` account and target the `controller` model on the controller you intend to change. Check the existing units first:

```text
juju status -m production:admin/controller --format yaml
```

On a machine cloud, if the controller charm cannot choose a unique database address and the provider supports spaces, {ref}`bind the endpoint <change-space-bindings-for-an-application>` `dbcluster` to the space that has the address the controller peers should use. For example, with an existing `db-space`:

```text
juju bind -m production:admin/controller controller dbcluster=db-space
```

From one unit, add two on either a machine or Kubernetes cloud:

```text
juju add-unit -m production:admin/controller controller -n 2
```

Run `juju status -m production:admin/controller --format yaml` again after the units settle. On machines, look for three machines reporting `controller-cluster-role: voter`, not just three units. On Kubernetes, check for the expected unit count, idle agents and no workload errors. These checks show that the Kubernetes units are running; they do not show whether the replicas are database voters. If you have an accessible workload model, check that a request to it succeeds. This checks API access from your client, not whether it would survive the loss of an instance.

Before reducing the count, decide how much failure tolerance you need to keep. On machines, remove a unit by name, using the name reported by status. For example:

```text
juju remove-unit -m production:admin/controller controller/2
```

On Kubernetes, request a reduction by count instead of naming a unit. For example, to remove one:

```text
juju remove-unit -m production:admin/controller controller --num-units 1
```

Check the remaining units and controller health again after reducing the count.

```{ibnote}
See more: {ref}`command-juju-add-unit`, {ref}`command-juju-remove-unit`
```

(collect-metrics-about-a-controller)=
## Collect metrics about a controller

```{ibnote}
See also: {ref}`collecting-controller-metrics`
```

```{ibnote}
See more: [Charmhub | `juju-controller` > Endpoint metrics-endpoint > List of metrics](https://charmhub.io/juju-controller/docs/endpoint-metrics-endpoint-metrics)
```

To feed these metrics into Prometheus, you must first configure Prometheus to scrape them.

You can do that automatically via Juju relations or manually.

### Configure Prometheus automatically

```{important}
As the required Prometheus charm is only available for Kubernetes, this option requires a Kubernetes cloud.

If you're already on a Kubernetes cloud: While it is possible to deploy Prometheus directly on the controller model, it's always best to keep your observability setup on a different model (and ideally also a different controller and a different cloud region or cloud).
```

To configure Prometheus to scrape the controller for metrics automatically, on a Kubernetes cloud add a model; on it, deploy `prometheus-k8s`, either directly or through the [Canonical Observability Stack](https://documentation.ubuntu.com/observability/); offer `prometheus-k8s`' `metrics-endpoint` for cross-model relations; switch to the controller model and integrate the controller application with the offer; wait until `juju status --relations` shows that everything is up and running; query Prometheus for your metric of interest / set up a Grafana dashboard and view the metrics collected by Prometheus there.


`````{dropdown} Example workflow using Prometheus and Grafana from COS

Assumes your controller application and Prometheus are on different models on the same Kubernetes cloud and that you are deploying Prometheus (`prometheus-k8s`) through the Canonical Observability Stack bundle (`cos-lite`). However, the logic would be entirely the same if they were on the same controller but different clouds (multi-cloud controller setup) or on different controllers on different clouds (except in some cases you may also have to explicitly grant access to the offer).

First, deploy COS, offer Prometheus, and integrate Prometheus with your controller.

```text
$ juju add-model observability

$ juju deploy cos-lite

$ watch -n 1 -c juju status -m cos-lite --color

$ juju offer prometheus:metrics-endpoint

$ juju switch controller

$  juju integrate controller admin/observability.prometheus

$  juju status --relations

```

Now, either query Prometheus directly or set up a Grafana dashboard and view the metrics there.

````{dropdown} Query Prometheus directly

Use `curl` on the pattern `<Prometheus_unit_IP_address>:9090api/v1/query?query=<metric>`. For example:

```text
$  curl 10.1.170.185:9090/api/v1/query?query=juju_apiserver_request_duration_seconds
```

````

````{dropdown} View metrics in a Grafana dashboard

On the observability model, use the Grafana charm's `get-admin-password` to generate an admin password:


```text
$ juju switch observability
$ juju run grafana/0 get-admin-password
# Example output:
Running operation 1 with 1 task
  - task 2 on unit-grafana-0

Waiting for task 2...
admin-password: 0OpLUlxJXQaU
url: http://10.238.98.110/observability-grafana
```

On your local machine, open a browser window and copy-paste the Grafana URL. In the username field, enter 'admin'. In the password field, enter the `admin-password`. If everything has gone well, you should now be logged in.

On the new screen, in the top-right, click on the Menu icon, then **Dashboards**. Then, on the new screen, in the top-left, click on **New**, **Upload dashboard JSON file**, and upload your Grafana dashboard definition file, for example, the JSON Grafana-dashboard-definition file below; then, in the IL3-2 field, from the dropdown, select the suggested `juju_observability...` option.

[Juju Controllers-1713888589960.json|attachment](https://discourse.charmhub.io/uploads/short-url/yOxvgum6eo3NmMxPaTRKLOLmbo0.json) (200.9 KB)


On the new screen, at the very top, expand the Juju Metrics section and inspect the results.

Make a change to your controller (e.g., run `juju add-model test` to add another model and trigger some more API server connections) and refresh the page to view the updated results!

````
`````

```{ibnote}
See more:
- [Charmhub | `juju-controller` > `metrics-endpoint | prometheus-scrape`](https://charmhub.io/juju-controller/integrations#metrics-endpoint)
- [Charmhub | `juju-controller` > Endpoint `metrics-endpoint`: List of metrics](https://charmhub.io/juju-controller/docs/dpoint-metrics-endpoint-metrics)
 - [Charmhub | `prometheus-k8s` > `metrics-endpoint`](https://charmhub.io/prometheus-k8s/integrations#metrics-endpoint)
- [Charmhub | `cos-lite`](https://charmhub.io/cos-lite)
- {ref}`switch-to-a-different-model`
- {ref}`add-a-cross-model-relation`
```


### Configure Prometheus manually

To scrape a controller directly, make sure Prometheus can reach its HTTPS API endpoint. This example uses a controller named `production` at `controller.example.net:17070`.

1. As a {ref}`controller superuser <user-access-controller-superuser>`, create a dedicated Juju user, set its password, and grant it read access to the controller model:

   ```text
   juju add-user -c production prometheus
   juju change-user-password -c production prometheus
   juju grant -c production prometheus read admin/controller
   ```

2. Save the controller's CA certificate, then copy `juju-ca.crt` to a path readable by Prometheus:

   ```text
   juju controller-config -c production ca-cert > juju-ca.crt
   ```

3. Add this job to your Prometheus configuration. Replace the target with the API address and port reachable from Prometheus, set the Juju user's password, and use the path where you installed the CA certificate. The example uses `juju-apiserver` to verify the certificate served directly by Juju. If you connect through an endpoint serving a different certificate, use the CA and server name for that certificate.

   ```yaml
   scrape_configs:
     - job_name: juju
       metrics_path: /introspection/metrics
       scheme: https
       static_configs:
         - targets: ["controller.example.net:17070"]
       basic_auth:
         username: user-prometheus
         password: "<password>"
       tls_config:
         ca_file: /path/to/juju-ca.crt
         server_name: juju-apiserver
   ```

(upgrade-a-controller)=
## Upgrade a controller

```{ibnote}
See also: {ref}`upgrading-a-controller`
```

Choose the procedure by version: upgrade a patch in place, or replace the controller to move to a new major or minor version. A controller upgrade is separate from upgrading its workload models.

(upgrade-a-controllers-patch-version)=
### Upgrade a controller's patch version

```{ibnote}
See also: {ref}`upgrading-a-controller`
```

Sign in as a {ref}`controller superuser <user-access-controller-superuser>`. First dry-run the upgrade on the target controller to check the latest patch on its current agent stream:

```text
juju upgrade-controller -c production --dry-run
```

If preflight passes, request the upgrade:

```text
juju upgrade-controller -c production
```

To choose a different target patch in the same major and minor release, pass `--agent-version` to both commands. The upgrade request does not wait for all instances to finish. Check controller status after the request instead of treating the configured target as the running version.

```{ibnote}
See more: {ref}`command-juju-upgrade-controller`
```

(upgrade-a-controllers-minor-or-major-version)=
### Upgrade a controller's minor or major version

```{ibnote}
See also: {ref}`upgrading-a-controller`
```

Use a client of the target release to {ref}`bootstrap a new controller <bootstrap-a-controller>`. Recreate the controller configuration, clouds, users and access they need on the new controller.

Before migrating, make sure the target can import the source's model export format. If the target supports the source's release line but needs a newer format, patch the source to a compatible version. A newer source format needs a target that supports it. A source on an older, unsupported release line cannot migrate directly. Then {ref}`migrate the workload models <migrate-a-model>` and {ref}`upgrade them <upgrade-a-model>` as needed.

```{ibnote}
See more: {ref}`upgrade-your-juju-components-minor-or-major-version`
```

(back-up-a-controller)=
## Back up a controller

```{ibnote}
See also: {ref}`backing-up-a-controller`
```

As a {ref}`controller superuser <controller-superuser-access>`, choose a quiet period when models are not being created, removed, or upgraded. Target the controller model of the controller to back up:

```text
juju create-backup -m production:admin/controller --filename production.tar.gz
```

Keep the downloaded `production.tar.gz` and `production.assert` together in restricted storage. The checksum detects a mismatch; the unsigned assertion is not proof of the archive's origin.

The archive includes storage records, not the contents of workload volumes. Back up the volume data separately; controller recovery cannot restore it.

```{ibnote}
See more: {ref}`command-juju-create-backup`
```

(attempt-to-recover-a-controller)=
(recover-a-controller)=
## Recover a controller

```{ibnote}
See also: {ref}`recovering-a-controller`
```

Use a backup in which `admin` had {ref}`controller login access or higher <controller-login-access>`. The account can have been disabled.

Choose a compatible client version using the requirements in {ref}`juju recover <command-juju-recover>`. On that client, make sure the cloud named in the backup is available locally, has the recorded provider type, and that you have credentials to provision on it.

- **Machine cloud**: Make the archived region available if the backup records one. Make sure a Juju SSH private key is available on the recovering client. Recovery installs its matching public key for SSH access to the replacement machine, not for controller API access.
- **Kubernetes**: For a personal cloud, load a local kubeconfig context with the same name as the cloud so Juju can detect the host-cloud region or fall back to `other`. To import a missing definition, see {ref}`juju add-k8s <command-juju-add-k8s>` for automatic discovery and `--region`. If there is no matching context for an existing personal cloud, set `host-cloud-region` in its cloud definition file and supply the file with `juju update-k8s <cloud-name> --client -f <file>`. Juju selects the allocation region locally rather than taking it from the archive.

Before recovering on Kubernetes, check the backup source, cluster and CA, and replacement volume capacity against the {ref}`Controller recovery requirements <recovering-a-controller>`.

Do not use controller recovery as a failover procedure.

With the archive and its matching assertion, run:

```text
juju recover production.tar.gz production.assert
```

After recovery, reconnect your existing Juju agents manually. If `admin` was disabled on the source and you want to keep it disabled, {ref}`disable it again <disable-a-user>` once recovery is complete.

```{ibnote}
See more: {ref}`command-juju-recover`
```

## Remove a controller

```{ibnote}
See also: {ref}`removing-things`
```

Use orderly destruction first. Emergency cleanup cannot promise to remove everything at the cloud.

```{note}
To remove only this client's connection details, see {ref}`unregister-a-controller`.
```


(destroy-a-controller)=
### Destroy a controller

```{ibnote}
See also: {ref}`destroying-a-controller`
```

Sign in as a {ref}`controller superuser <user-access-controller-superuser>`. If model command blocks prevent destruction, review why those protections are in place before clearing them. The {ref}`command-juju-enable-destroy-controller` command clears blocks across models, including ones unrelated to destruction.

```{warning}
`--release-storage` applies to workload models only. Orderly teardown requests destruction of controller-model storage. Back up any data you need before continuing.
```

Check storage in each model first. When a storage choice is required, the command fails without one rather than prompting for it. Choose `--release-storage` to relinquish management of storage in workload models, or `--destroy-storage` to request its destruction.

Pass `--destroy-all-models` to include workload models. For example, to destroy `aws` and its models while requesting release of persistent storage in its workload models:

```text
juju destroy-controller aws --destroy-all-models --release-storage
```

Type the controller name to confirm, or use `--no-prompt` to skip confirmation. If the command fails after starting removal, check what is still present before retrying.

```{ibnote}
See more: {ref}`command-juju-destroy-controller`
```

(kill-a-controller)=
### Kill a controller

If {ref}`orderly destruction <destroy-a-controller>` fails, you can try `kill-controller`. It requests destruction of workload models and their storage when it can reach the API. It offers no release option. For example, to attempt forcible removal of `aws`:

```text
juju kill-controller aws
```

Direct cloud cleanup is best effort. An unreachable controller can prevent this cleanup. Inspect the controller cloud and any clouds where its workload models run for resources left behind.

```{ibnote}
See more: {ref}`command-juju-kill-controller`
```
