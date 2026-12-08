---
myst:
  html_meta:
    description: "Learn how to view, filter, and manage logs from Juju controllers, models, units, and machines for troubleshooting and monitoring."
---

(manage-logs)=
# How to manage logs

```{ibnote}
See also: {ref}`log`
```

## Manage the logs

(stream-the-logs)=
### Stream the logs

```{ibnote}
See also: {ref}`Reading model logs <reading-model-logs>`
```

When the controller uses its local log sink, run `debug-log` to read model logs. For example, to print up to 20 recent records from model `frontend` and exit:

```text
juju debug-log -m frontend --limit 20
```

To print recent records and then follow new ones in that model, use `juju debug-log -m frontend --tail` and press `Ctrl+C` when you have enough output. To read logs from a controller that forwards them, open the configured Loki store instead.

```{ibnote}
See more: {ref}`command-juju-debug-log`
```

````{dropdown} Troubleshoot Kubernetes workloads
To view the `prometheus` workload container's log, select that container in the workload pod:

```text
kubectl -n monitoring logs pod/prometheus-0 -c prometheus
```

```{ibnote}
See more: [Kubernetes | `kubectl logs`](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_logs/)
```

View logs from a particular Pebble service with `pebble logs`:

```text
juju ssh --container prometheus prometheus/0 \
  /charm/bin/pebble logs prometheus
```

```{ibnote}
See more: [Pebble | `pebble logs`](https://documentation.ubuntu.com/pebble/reference/cli-commands/#reference-pebble-logs-command)
```

View logs for a Pebble service that failed to start with `pebble services` and `pebble tasks`:

```text
# get the ID of the failed change with pebble services:
$ juju ssh --container prometheus prometheus/0 /charm/bin/pebble changes
ID   Status  Spawn                   Ready                   Summary
30   Error   yesterday at 21:31 UTC  yesterday at 21:31 UTC  Replan service "prometheus"
31   Done    yesterday at 21:38 UTC  yesterday at 21:38 UTC  Execute command "/usr/bin/promtool"
32   Done    yesterday at 21:38 UTC  yesterday at 21:38 UTC  Replan service "prometheus"

# query for the logs with pebble tasks:
$ juju ssh --container prometheus prometheus/0 /charm/bin/pebble tasks 30
Status  Spawn                   Ready                   Summary
Error   yesterday at 21:31 UTC  yesterday at 21:31 UTC  Start service "prometheus"

......................................................................
Start service "prometheus"

2023-03-07T21:31:39Z INFO Most recent service output:
    (...)
    ts=2023-03-07T21:31:39.309Z caller=web.go:561 level=info component=web msg="Start listening for connections" address=0.0.0.0:9090
    ts=2023-03-07T21:31:39.309Z caller=main.go:807 level=error msg="Unable to start web listener" err="listen tcp 0.0.0.0:9090: bind: address already in use"
2023-03-07T21:31:39Z ERROR cannot start service: exited quickly with code 1
```

```{ibnote}
See more: [Pebble | `pebble services`](https://documentation.ubuntu.com/pebble/reference/cli-commands/#reference-pebble-services-command), [Pebble | `pebble tasks`](https://documentation.ubuntu.com/pebble/reference/cli-commands/#reference-pebble-tasks-command)

```
````

(configure-the-logging-level)=
### Configure the logging level

```{ibnote}
See also: {ref}`Configuring log capture <configuring-log-capture>`
```

To capture detailed agent logs for an event in model `frontend`, first record the model's current logging setting:

```text
juju model-config -m frontend logging-config
```

Set the new level before reproducing the event. For example, to capture `DEBUG` output from unit agents while keeping the root level at `INFO`, run:

```text
juju model-config -m frontend 'logging-config=<root>=INFO;unit=DEBUG'
```

To capture `DEBUG` for unit `mysql/0` instead of every unit, replace `unit=DEBUG` with `unit.mysql/0=DEBUG` in `logging-config`. An agent with its own logging override uses that override. Setting any filter to `TRACE` requires controller superuser access. Restore the original setting after collecting the logs to limit extra log volume.

```{ibnote}
See more: {ref}`command-juju-model-config`, {ref}`model-config-logging-config`
```

(forward-logs-to-an-external-logsink)=
(forward-logs-to-loki)=
### Forward logs to Loki

```{ibnote}
See also: {ref}`Forwarding model logs <forwarding-model-logs>`
```

To forward a controller's model logs, integrate its `controller:loki-push-api` endpoint with a Loki Push API provider. Before integrating, make sure the advertised push URL is reachable from the controller and the agents that will send logs.

For an HTTPS push URL, use the [CA provider for the endpoint's certificate](https://discourse.charmhub.io/t/deployment-blueprint-ca-trust-best-practices/18386). Integrate its certificate-transfer endpoint with `controller:loki-push-api-ca-cert` to give the controller charm that CA certificate.

```{warning}
Forwarding changes the log destination for the controller's models. Plan where to read new logs before enabling it: `juju debug-log` doesn't stream records while forwarding is enabled.
```

If the provider is in the controller model, integrate the two endpoints there. For example, for a [Loki charm](https://charmhub.io/loki-k8s) named `loki-k8s` and a controller model named `controller`, run:

```text
juju integrate -m controller controller:loki-push-api loki-k8s:logging
```

If Loki is in a separate model, {ref}`offer the provider's logging endpoint <create-an-offer>` from that model, then {ref}`integrate with the offer <integrate-with-an-offer>` from the controller model using `controller:loki-push-api` as the local endpoint. The offer supplies the endpoint to the controller; it doesn't make the advertised push URL reachable from each logging agent.

In Loki, check for a new Juju log record from a model you manage before relying on forwarding. The relation alone doesn't verify delivery.

```{ibnote}
See more: {ref}`command-juju-integrate`
```

To return to the controller log sink, remove the Loki relation from the controller model. For the same-model example:

```text
juju remove-relation -m controller controller:loki-push-api loki-k8s:logging
```

Open a new `juju debug-log` session and check that it receives new records. Look in Loki for records sent there while forwarding was enabled.

```{ibnote}
See more: {ref}`command-juju-remove-relation`
```

## Manage the log files

(view-the-log-files)=
### View the log files

```{ibnote}
See also: {ref}`Agent log files <agent-log-files>`, {ref}`The machine-lock log file <the-machine-lock-log-file>`
```

On a machine model, open a shell to the machine whose agent you want to inspect. For example, to access machine `0` in model `frontend`:

```text
juju ssh -m frontend 0
```

If Juju SSH cannot reach an LXD instance, use LXD's [`lxc exec` shell route](https://documentation.ubuntu.com/lxd/latest/reference/manpages/lxc/exec/) for that instance:

```text
lxc exec <container-name> bash
```

After connecting to the machine, list `/var/log/juju` to choose a file. For example, to inspect the machine agent's file:

```text
ls /var/log/juju
less /var/log/juju/machine-0.log
```

```{ibnote}
See more: {ref}`command-juju-ssh`, {ref}`access-a-machine-via-ssh`
```

On Kubernetes, get the agent log from the `charm` container. For example, for pod `web-0` in namespace `frontend`:

```text
kubectl -n frontend logs pod/web-0 -c charm
```

```{ibnote}
See more: [Kubernetes | `kubectl logs`](https://kubernetes.io/docs/reference/kubectl/generated/kubectl_logs/)
```

````{dropdown} Example for a controller machine

```text
# SSH into machine 0 of the controller model:
juju ssh -m controller 0

# Navigate to the logs directory:
cd /var/log/juju

# List the contents:
ls

# View, e.g., the audit log file:
cat audit.log
```

````

(control-the-log-file-rotation)=
### Control the log file rotation

```{ibnote}
See also: {ref}`Agent log files <agent-log-files>`
```

To set the maximum size and number of backups for the controller's local sink and file-based agent logs, set the controller keys at bootstrap. For example, to create controller `lab` on the `localhost` cloud with 20 MB files and three backups:

```text
juju bootstrap localhost lab --config agent-logfile-max-size=20M --config agent-logfile-max-backups=3
```

```{ibnote}
See more: {ref}`command-juju-bootstrap`, {ref}`controller-config-agent-logfile-max-size`, {ref}`controller-config-agent-logfile-max-backups`
```

On an existing controller, {ref}`set the controller configuration <configure-a-controller>` to supply new rotation values to agents when you provision machines. Restarting an existing agent does not apply the new values.

- The following config settings configure the audit log files (note the missing "file" in the key name compared to the agent log file settings):

* `audit-log-max-backups`
* `audit-log-max-size`
