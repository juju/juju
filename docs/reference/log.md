---
myst:
  html_meta:
    description: "How Juju records and streams model logs, captures charm output, rotates agent files, and forwards model logs to Loki."
---

(log)=
# Log

```{ibnote}
See also: {ref}`Juju CLI | Manage logs <manage-logs>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Records in a model log
:caption: A Juju log can show one agent's activity or bring together records from several components. Here, the controller's local log sink collects records from a unit agent and a controller worker in the Storefront model log.
:alt: With local logging, the storefront unit agent and a controller worker both send storefront records to the model log in the controller's log sink.
```

In Juju, a log is a record of events reported by an {ref}`agent <agent>` or by a worker running on the {ref}`controller <controller>`. A {ref}`model <model>` log brings together records from the components that act on that model. A local agent log shows what one agent recorded on its own machine or in its own container.

(log-records)=
## Log records

Workers on the controller record activity for the controller itself or for a specific model, such as provisioning machines in that model. Machine and unit agents also record their own activity in the models they serve. Unit agents add {ref}`charm hook output and explicit charm messages <writing-charm-logs>` to the unit's model log when the logging level allows it.

A model log record identifies the emitting agent or controller and the model it was acting on. It carries a timestamp, a severity, a source location, and the message. The module name identifies the logger that emitted the record. Names such as `juju.worker.provisioner` group related loggers by separating levels with dots. Labels can add context shared by records from different modules.

(juju-agent-logs---kubernetes)=
(agent-log-files)=
## Agent log files

```{ibnote}
See also: {ref}`Juju CLI | View the log files <view-the-log-files>`, {ref}`Juju CLI | Control the log file rotation <control-the-log-file-rotation>`
```

On a machine, an {ref}`agent <agent>` that writes to a file uses its name, for example `/var/log/juju/machine-0.log` or `/var/log/juju/unit-web-0.log`. In Kubernetes, the {ref}`unit agent <unit-agent>` writes to the log output of the `charm` container. Workload containers have their own output.

The {ref}`agent-logfile-max-size <controller-config-agent-logfile-max-size>` and {ref}`agent-logfile-max-backups <controller-config-agent-logfile-max-backups>` settings control rotation for file-based agent logs and the consolidated controller log. The defaults are 100 MB per file and two compressed backups. Set a positive backup count. The `model-logfile-max-size` and `model-logfile-max-backups` settings do not control the consolidated log.

(the-audit-log-file)=
## The audit log file

The audit log file (`/var/log/juju/audit.log`) logs all the client commands and all the API calls and errors responses associated with a {ref}`controller <controller>`, classified as one of the following:

-   *Conversation:* A collection of API methods associated with a single top-level CLI command.
-   *Request:* A single API method.
-  *ResponseErrors:* Errors resulting from an API method

The audit log file can be found only on controller machines.

(the-machine-lock-log-file)=
## The machine-lock log file

The machine-lock log file (`machine-lock.log`) records completed uses of the lock that coordinates work on a Juju {ref}`machine <machine>`. At the start of release, Juju records the time, the agent and worker names, and any comment. The worker can be a unit's uniter (the worker that runs {ref}`hooks <hook>`), the container provisioner, or the worker executing a command on the machine. For a relation hook, the comment includes the {ref}`relation <relation>` ID. Juju rotates this file at 10 MB and keeps up to five compressed backups.

The file records history. To find the current holder and waiting agents, use {ref}`the juju_machine_lock command <juju_machine_lock>` on the machine.

(machine-lock-log-timings)=
### Machine lock log timings

`waited` is the time from the worker requesting the lock to acquiring it. `held` is the time from acquisition to the start of release. For a hook operation that takes the lock, `held` includes preparation, execution and any commit; it is not the charm handler's running time. Both durations are rounded to the nearest second: `waited 0s` can be a wait of less than half a second.

(juju-agent-logs---machines)=
(model-log-files)=
(the-logsink-log-file)=
(reading-model-logs)=
## Reading model logs

```{ibnote}
See also: {ref}`Juju CLI | Stream the logs <stream-the-logs>`
```

Reading a model log returns records for that {ref}`model <model>`. When the controller isn't {ref}`forwarding model logs to Loki <forwarding-model-logs>`, its log sink collects the records in `logsink.log` on the controller. In a high-availability deployment, a controller member's file contains the records received by that member, so one file can miss events handled by another member.

A recent read selects up to the requested number of matching records and returns them in file order. A replay starts at the beginning of the active file; it doesn't search rotated backups. A one-shot replay ends when it reaches the requested count or the end of the file. A following stream can pick up new records after rotation. The controller ends each stream when {ref}`max-debug-log-duration <controller-config-max-debug-log-duration>` expires (24 hours by default).

A reader can filter by emitting entity, module, minimum severity or label. Entity patterns can match a set of source tags. A module filter matches the module name itself and names that start with it followed by a dot. Label inclusion matches at least one of the selected key-value pairs.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` on that model, or a {ref}`controller superuser <controller-superuser-access>` on its controller.

(configuring-log-capture)=
## Configuring log capture

```{ibnote}
See also: {ref}`Juju CLI | Configure the logging level <configure-the-logging-level>`
```

The {ref}`logging-config <model-config-logging-config>` setting controls what agents record from the time they apply it. Filtering a model log changes what comes back to the reader; it can't recover events that the agents didn't record. When no logging configuration or environment override is set, the default is `INFO` at the root of the logger tree. An agent's configured logging override takes precedence over the model's setting for that agent.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` on the model. A change to a logging configuration that contains `TRACE` also requires {ref}`controller superuser access <controller-superuser-access>`.

(writing-charm-logs)=
## Writing charm logs

A {ref}`charm <charm>` can emit a message through its {ref}`unit agent <unit-agent>`. The agent applies its capture level to the message. An explicit message written during a relation hook includes the relation endpoint name and ID.

The agent also logs a hook process's standard output at `DEBUG` and standard error at `WARNING`. To observe standard output in the model log, the unit's capture level must admit `DEBUG` before the hook runs, and the reader's filter must admit those records.

(forwarding-model-logs)=
## Forwarding model logs

```{ibnote}
See also: {ref}`Juju CLI | Forward logs to Loki <forward-logs-to-loki>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Forwarding model records to Loki
:caption: A Loki integration changes where the controller and its agents send model logs. Once the unit agent in this example receives the controller's forwarding configuration, it sends new records directly to Loki.
:alt: The controller charm supplies a Loki endpoint to the controller. A unit agent receives the configuration from the controller and sends new model records to Loki.
```

Forwarding sends new model log records to an external Loki endpoint instead of the controller log sink. The controller charm accepts one Loki Push API integration, and its endpoint applies across the controller's models. When the push URL uses HTTPS and certificate verification is enabled, the controller charm requires the endpoint's CA certificate.

While forwarding is enabled, a new model log stream returns a forwarding notice and closes. Read the new records in Loki. Removing the endpoint returns new logs to the controller's sink once the agents receive the updated configuration.

(model-logs-after-migration)=
## Model logs after migration

```{ibnote}
See also: {ref}`Juju CLI | Migrate a model <migrate-a-model>`
```

When Juju migrates a model from a controller that uses its local sink, it sends the model's available records from the active source file to the destination controller's current log backend.

If the source controller forwards to Loki, Juju skips copying the history. Look for prior records in the source Loki store and new records at the destination controller's log backend. The source controller's migration worker logs a cutover marker with the model UUID, migration ID and cutover time.
