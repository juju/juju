---
myst:
  html_meta:
    description: "Juju hooks reference: charm lifecycle events, hook execution, idempotency, and Ops framework integration for application state management."
---

(hook)=
# Hook

In Juju, a **hook** is a notification from  the controller agent through the unit agent to the charm that the internal representation of Juju has changed in a way that requires a reaction from the charm so that the unit's state and the controller's state can be reconciled.

For a charm written with [Ops](https://ops.readthedocs.io/en/latest/), Juju hooks are translated into Ops events, specifically, into classes that inherit from [`HookEvent`](https://ops.readthedocs.io/en/latest/reference/ops.html#ops.HookEvent).

Whenever a hook event is received, the associated event handler should ensure the current charm configuration is properly reflected in the underlying application configuration.
Invocations of associated handlers should be idempotent and should not make changes to the environment, or restart services, unless there is a material change to the charm's configuration, such as a change in the port exposed by the charm, addition or removal of a relation which may require a database migration or a "scale out" event for high availability, or similar.

Handlers must not assume that the underlying applications or services have been started and should not assume anything about order of hook execution, except in limited situations described below.

## Hook kinds

All hooks share a lot of common behaviour in terms of the environment in which they run, how charms
are notified that a hook event has occurred, how errors are reported, and how a user might respond to
a unit being in an error state due to a failed hook execution etc.

Some hooks can also be grouped according to the Juju subsystem they represent (relations, secrets, storage, workload/Pebble).

```{ibnote}
See more: {ref}`list-of-hooks`
```

(hook-execution)=
## Hook execution

Hooks are run with environment variables set by Juju to expose relevant contextual configuration to the charm.

The Juju environment variables are set in addition to those supplied by the execution environment itself.

All hooks get a common set of environment variables; in addition, some hooks (or hook kinds) also get hook (hook kind) specific environment variables, as specified in the documentation for each hook.

(hook-execution-guarantees)=
### Hook execution guarantees

A hook runs as one pass of a fixed cycle: A state change on the controller wakes the unit agent, the unit agent runs the hook, and it serves every hook command the charm calls on the charm's behalf. The charm keeps no memory between runs: Everything it needs arrives through hook commands, on demand, from the controller database. Four guarantees follow from the way the unit agent runs a hook:

- **One hook at a time per machine.** Hooks of different units on one machine share its execution lock, so they run one after another. Hooks on different machines run independently.
- **Config is read once.** The unit agent fetches the application configuration when a hook command first needs it and reuses that value for the rest of the hook.
- **Hook writes are buffered.** Relation settings, charm secret metadata, charm state and port changes are sent to the controller in a single commit when the hook exits successfully. A failed hook does not submit that commit. An external secret backend can receive content writes or deletions before the controller receives the commit. `status-set` takes effect immediately.
- **Leadership is a lease.** A successful leadership check holds for about 30 seconds, so the answer can change during a longer hook. A unit that finds it is not the leader stays a minion for the rest of the hook.

The guarantees are independent: None builds on another, and none implies an order across machines or across the hooks of different units. Timing of access within a hook:

| State | When the hook reads it | When the hook writes it |
|---|---|---|
| Configuration | On first use, then reused | Read-only |
| Relation settings | On demand, then reused | Buffered; committed on clean exit |
| Secrets | On demand, at each `secret-get` | Metadata buffered until clean exit; external content changes can precede the controller commit |
| Charm state | On demand, then reused | Buffered; committed on clean exit |
| Opened and closed ports | Not read | Buffered; committed on clean exit |
| Action results | Not read | Buffered; sent when the action ends |
| Unit and application status | On demand | Immediate, at each `status-set` |
| Leadership | At each check | Read-only |

With the Ops framework, `StoredState` backed by the controller (`use_controller_storage=True`) is charm state in this sense: Ops reads it on demand and the unit agent commits it only when the charm exits with code 0, so the changes of a failed run are lost. `StoredState` kept in the unit's local storage, and `Container.can_connect()` (a direct check of the Pebble server), never reach the controller.

```{ibnote}
See more: {ref}`list-of-hooks`
```

## Hook ordering

A charm's lifecycle consists of distinct **phases**:
* installation
* operation
* upgrade
* teardown

Generally, no assumptions can be made about the order of hook execution. However, there are some limited guarantees
about hook sequencing during install, upgrade, and relation removal.

In normal operation, a unit will run at least the {ref}`hook-install`, {ref}`hook-start`, {ref}`hook-config-changed` and {ref}`hook-stop` hooks over the course of its lifetime.

(installation-phase)=
### Installation phase

When a charm is first deployed, the following hooks are executed in order before a charm reaches its operation phase:

* {ref}`hook-storage-attached` (for machine charms if the unit has storage)
* {ref}`hook-install`
* {ref}`hook-config-changed`
* {ref}`hook-start`

```{note}
Only machine charms have the behaviour where the {ref}`hook-storage-attached` hook must run before the {ref}`hook-install` hook.
See {ref}`storage hooks <storage-hooks>` for more details.
```

(operation-phase)=
### Operation phase

This phase occurs when a charm has completed its installation operations and starts responding to events which correspond to interesting (relevant) changes to the Juju model.
The behaviour when in this phase can be explained by understanding the events which trigger the execution of the different hook kinds, and the context in which the hooks execute.
This is covered in subsequent sections where hook kinds are explored in more detail.

(upgrade-phase)=
### Upgrade phase

When a charm is upgraded, the {ref}`hook-upgrade-charm` hook is followed by a {ref}`hook-config-changed` hook.

The {ref}`hook-upgrade-charm` hook always runs once immediately after the charm directory
contents have been changed by an unforced charm upgrade operation, and *may* do
so after a forced upgrade; but will *not* be run after a forced upgrade from an
existing error state. (Consequently, neither will the {ref}`hook-config-changed` hook that
would ordinarily follow the {ref}`hook-upgrade-charm` hook.)

(teardown-phase)=
### Teardown phase

When a unit is to be removed, the following hooks are executed:

* {ref}`hook-storage-detaching` | {ref}`hook-relation-broken` (before `stop`; the order between them is not specified)
* {ref}`hook-stop`
* {ref}`hook-remove`

The {ref}`hook-remove` hook is the last hook a unit will ever see before being removed.

## Errors in hooks

Hooks should ideally be idempotent, so that they can fail and be re-executed
from scratch without trouble. Charm code in hooks does not have complete control
over the times the hook might be unexpectedly aborted: if the unit agent process is
killed for any reason while running a hook, then when it recovers it will treat that
hook as having failed -- just as if it had returned a non-zero exit code -- and
request user intervention.

Hooks should be written to expect that users could (and probably will) attempt to
re-execute failed hooks before attempting to investigate or understand the situation.
Hook code should therefore make every effort to ensure hooks are idempotent when
aborted and restarted.

The most sophisticated charms will consider the nature of their operations with
care, and will be prepared to internally retry any operations they suspect of
having failed transiently (to ensure that they only request user intervention in
the most trying circumstances) as well as careful to log any relevant
information or advice before signalling the error.

(list-of-hooks)=
## List of hooks

This section gives the complete list of hooks.

Where hooks belong to a kind, we nest them under that kind; otherwise, under "other". Thus:

* {ref}`relation-hooks`
* {ref}`secret-hooks`
* {ref}`storage-hooks`
* {ref}`workload-hooks`
* {ref}`other-hooks`

In all cases we cover
- What triggers the hook?
- Which environment variables is it executed with?
- Who gets it?

(relation-hooks)=
### Relation hooks

On machines and Kubernetes, a unit agent selects relation events for the unit's explicit endpoints. The provider side of the implicit `juju-info` endpoint has no charm handler for these events; the subordinate's declared endpoint still participates. The {ref}`scope of the relation <relation-scope>` determines which counterpart units can trigger events.

`JUJU_RELATION` is the local endpoint name. `JUJU_RELATION_ID` combines it with the {ref}`model-local relation number <relation-identity>`, for example `database:7`. `JUJU_REMOTE_APP` identifies the counterpart application. When an event concerns a particular member, `JUJU_REMOTE_UNIT` names that unit; an application-only change has no remote unit.

The agent skips an unimplemented handler. See {ref}`committing relation settings <committing-relation-settings>` for what happens to staged changes when execution ends. A relation event does not establish that the workload has acted on new settings.

(hook-relation-broken)=
#### `<endpoint>-relation-broken`

For a tracked non-peer relation, the unit agent processes known member departures before breaking the local view. A relation can be broken without any member having joined. This event is the unit's opportunity to clean up; it does not announce that Juju has deleted the relation from the model. {ref}`Suspension <suspending-and-resuming-a-relation>` can also break the unit's view. After the broken hook commits, the unit leaves scope. The agent does not issue this broken hook for a peer relation.

(hook-relation-changed)=
#### `<endpoint>-relation-changed`

After a joined event for a counterpart, the next event for that relation is a changed event for the same unit. Other hooks can intervene. After the first changed event for that counterpart, the agent selects changed events from observed changes to member or application settings, not once per key assignment. An application settings change can identify the remote application without a remote unit, including on a container-scoped relation.

A handler should read the values it needs and handle missing keys. A writer can set several values in one hook before Juju {ref}`commits its settings <committing-relation-settings>`. Use a {ref}`charm secret <charm-secret>` for credentials, not a password in relation settings.

(hook-relation-created)=
#### `<endpoint>-relation-created`

The unit agent sets up a newly tracked relation on an explicit endpoint before processing counterpart units. A newly deployed unit can therefore see existing relations during setup. On a peer endpoint, the relation already exists when the first unit starts; a charm can initialise its peer relation settings here without waiting for a second unit.

(hook-relation-departed)=
#### `<endpoint>-relation-departed`

A departure concerns a previously known counterpart that has left this unit's view. During ordinary teardown the agent processes departures for the known members. `JUJU_DEPARTING_UNIT` identifies the local unit if it or its application is leaving; otherwise it identifies the departed counterpart. `JUJU_REMOTE_UNIT` alone does not distinguish the two cases.

A departed member is no longer in the current member list. Its {ref}`last recorded settings <reading-relation-settings-after-departure>` can still be readable. Departure is a {ref}`teardown event <teardown-phase>` for this membership, not a signal that every other unit has also left.

(hook-relation-joined)=
#### `<endpoint>-relation-joined`

A joined event identifies a newly seen counterpart unit. For a peer that is another unit of the same application. For a non-peer it is a unit on the other endpoint within the local unit's scope. Scaling an application can therefore produce a join without creating a relation. A one-unit peer has no other member to join. Use the following {ref}`changed event <hook-relation-changed>` to act on the counterpart's settings.

(secret-hooks)=
### Secret hooks

Secret hooks are used to:
* inform the owner of a secret that a revision should be removed because it has expired.
* inform the owner of a secret that it should be rotated because it has become stale.
* inform the owner of a secret that unused revisions can safely be removed.
* inform the consumer of a secret that a new revision is available.

Secret hooks operate in an environment with additional environment variables available:

* `JUJU_SECRET_ID` holds the ID of the secret.
* `JUJU_SECRET_LABEL` holds the label of the secret.
* `JUJU_SECRET_REVISION` holds the revision of the secret.

The `secret-expired` hook is triggered when the secret's expiry time has been reached and the expired secret revision should be removed.

The `secret-rotate` hook is triggered when a secret has become stale at the end of its rotation interval and a new revision should be created.

The `secret-remove` hook is triggered when there are revisions of a secret that are no longer being tracked by any consumers and can be safely removed.

The `secret-changed` hook is triggered when there is a new revision available for a previously consumed secret.

(hook-secret-changed)=
#### `secret-changed`

*What triggers it?*

When a charm reads the content of a secret to which it has been granted access, it becomes a consumer of that secret.
Having become a secret consumer, a charm receives the `secret-changed` event when the secret owner publishes a new secret revision.
This event gives the consuming charm the chance to read the updated content of the latest secret revision.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `JUJU_SECRET_ID` holds the ID of the secret that has a new revision.
* `JUJU_SECRET_LABEL` holds the label given to the secret by the consumer.

The secret label can be set whenever a secret's content is read by passing `--label <label>` to the `secret-get` command.
Thereafter, any subsequent `secret-changed` hooks will be run with this label.

*Who gets it*?

All units observing the affected secret.

For a {ref}`user secret <user-secret>`, `secret-changed` is the **only** secret hook an observer ever receives. It fires when the user updates the secret content with `juju update-secret`. The `juju grant-secret` command does **not** fire a hook; the secret only becomes observable after the user also configures the application with the secret URI (which triggers `config-changed`). User secrets have no rotate, expire, or remove lifecycle.

```{note}
Upon receiving that event (or at any time after that) a consumer can choose to:

 - Start tracking the latest revision by passing `--refresh` to the `secret-get` command.
 - Inspect the latest revision value, without tracking it just yet by passing `--peek` to the `secret-get` command.

 Without `--refresh` or `--peek`, the `secret-get` command continues to return the previously tracked revision, which may not be the latest.

Once all consumers have stopped tracking a specific outdated revision, the owner will receive a `secret-remove` hook to be notified of that fact, and can then remove that revision.
```

(hook-secret-expired)=
#### `secret-expired`

```{important}
Currently supported only for {ref}`charm secrets <charm-secret>`.
```

*What triggers it?*

Secret expiration enables the charm to define a moment in time when the given secret is obsoleted and should effectively stop working.
At that moment, Juju will inform the charm via the secret-expired hook that the given secret is expiring, at which point the charm has a chance to remove that particular secret revision from the model with the `secret-remove` command.

Until the charm indeed removes the expired secret revision, Juju will continue to regularly call the `secret-expired` hook to notify that the secret revision is supposed to be dropped.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `JUJU_SECRET_ID` holds the ID of the secret that is expiring.
* `JUJU_SECRET_REVISION` holds the revision that is expiring.
* `JUJU_SECRET_LABEL` holds the label given to the secret by the owner.

*Who gets it*?

The secret owner. For application owned secrets, the owner is the unit leader.

(hook-secret-remove)=
#### `secret-remove`
```{important}
Currently supported only for charm secrets.
```

*Who gets it*?

The secret owner. For application owned secrets, the owner is the unit leader.

*What triggers it?*

A secret revision no longer having any consumers and thus being safe to remove.

This situation can occur when:

- All consumers tracking a now-outdated revision have updated to tracking a newer one, so the old revision can be removed.
- No consumer is tracking an intermediate revision, and a newer one has already been created. So there is a orphaned revision which no consumer will ever be able to peek or update to, because there is already a newer one the consumer would get instead.

In short, the purpose of this event is to notify the owner of a secret that a specific revision of it is safe to remove: no charm is presently observing it or ever will be able to in the future.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `JUJU_SECRET_ID` holds the ID of the secret that is expiring.
* `JUJU_SECRET_REVISION` holds the revision that can be removed.
* `JUJU_SECRET_LABEL` holds the label given to the secret by the owner.

(hook-secret-rotate)=
#### `secret-rotate`
```{important}
Currently supported only for charm secrets.
```

*What triggers it?*

Secret rotation enables the charm to define a moment in time when the given secret becomes stale and should be updated to generate a new revision.
At that moment, Juju will inform the charm via the `secret-rotate` hook that the given secret is stale, at which point the charm has a chance to add a new secret revision to the model with the `secret-set` command.
Until the charm updates the secret to create a new revision, Juju will continue to regularly call the `secret-rotate` hook to notify that the secret is supposed to be updated.

The secret rotation interval is specified using a named rotation policy, one of: `never`, `hourly`, `daily`, `weekly`, `monthly`,
`quarterly`, `yearly`.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `JUJU_SECRET_ID` holds the ID of the secret that needs rotation.
* `JUJU_SECRET_LABEL` holds the label given to the secret by the owner.

*Who gets it*?

The secret owner. For application owned secrets, the owner is the unit leader.

(storage-hooks)=
### Storage hooks

The unit agent delivers storage hooks when storage becomes available to a unit or is about to be detached. Each hook name starts with the charm's storage name: For storage named `database`, a charm can implement `database-storage-attached`, `database-storage-detaching`, or both.

For an attachment that has been provisioned, the hook environment includes:

* `JUJU_STORAGE_ID` holds the ID of the storage.
* `JUJU_STORAGE_LOCATION` is the mount point for a filesystem or the device path for block storage.
* `JUJU_STORAGE_KIND` holds the kind of storage (`block` or `filesystem`).

On machines, the unit agent waits for initial storage attachments before `install`. For storage added later, other hooks can run while the attachment is pending. On Kubernetes, the initial hook sequence runs through `start` before the agent delivers storage-attached hooks.

A charm can {ref}`list its unit's storage IDs <hook-command-storage-list>` and {ref}`inspect an attachment <hook-command-storage-get>`. On machines, when a charm {ref}`requests more storage <hook-command-storage-add>` during a hook, Juju applies the request at hook commit. If the unit is dying by then, Juju drops the request. Kubernetes hook commit does not support these additions.

(hook-storage-attached)=
#### `<storage>-storage-attached`

*What triggers it?*

The unit agent runs the charm's handler once it has a provisioned attachment for the unit.

(hook-storage-detaching)=
#### `<storage>-storage-detaching`

*What triggers it?*

When Juju {ref}`detaches storage from a unit <detaching-storage-from-a-unit>`, the unit agent runs the detaching hook if it previously committed the attached hook for that attachment. This also applies to detachment from a running unit. Committing the detaching hook starts cleanup of the attachment. While a unit is being removed, this hook runs before `stop`, and `stop` does not run until the detaching hook has committed for each storage attachment that had an attached hook committed. Storage whose attached hook never committed gets no detaching hook.

(workload-hooks)=
### Workload (Pebble) hooks

> Currently Kubernetes only.

Workload (Pebble) hooks are used to inform the charm about events related to a Pebble managed workload.

The hook names that these kinds represent will be prefixed by the workload/container name; for example, `mycontainer-pebble-ready`.

Workload hooks operate in an environment with additional environment variables available:

* `JUJU_WORKLOAD_NAME` holds the name of the container to which the hook pertains.
* `JUJU_NOTICE_ID` holds the Pebble notice ID.
* `JUJU_NOTICE_TYPE` holds the Pebble notice type.
* `JUJU_NOTICE_KEY` holds the Pebble notice key.
* `JUJU_PEBBLE_CHECK_NAME` holds the name of the Pebble check.

(hook-container-pebble-check-failed)=
#### `<container>-pebble-check-failed`
```{important}
Kubernetes sidecar charms only.
```

```{versionadded} 3.6
```

*What triggers it?*

A Pebble check passing the failure threshold.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `$JUJU_WORKLOAD_NAME` holds the name of the container to which the hook pertains.
* `$JUJU_PEBBLE_CHECK_NAME` holds the name of the Pebble check.

*Who gets it*?

The charm responsible for the container to which the hook pertains.

(hook-container-pebble-check-recovered)=
#### `<container>-pebble-check-recovered`
```{important}
Kubernetes sidecar charms only.
```

```{versionadded} 3.6
```

*What triggers it?*

A Pebble check passing after previously reaching the failure threshold.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `$JUJU_WORKLOAD_NAME` holds the name of the container to which the hook pertains.
* `$JUJU_PEBBLE_CHECK_NAME` holds the name of the Pebble check.

*Who gets it*?

The charm responsible for the container to which the hook pertains.

(hook-container-pebble-custom-notice)=
#### `<container>-pebble-custom-notice`
> Kubernetes sidecar charms only

*What triggers it?*

A Pebble notice of type "custom" occurring.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>` and:

* `JUJU_WORKLOAD_NAME` holds the name of the container to which the hook pertains.
* `JUJU_NOTICE_ID` holds the Pebble notice ID.
* `JUJU_NOTICE_TYPE` holds the Pebble notice type.
* `JUJU_NOTICE_KEY` holds the Pebble notice key.

*Who gets it*?

The charm responsible for the container to which the hook pertains.

(hook-container-pebble-ready)=
#### `<container>-pebble-ready`
```{important}
Kubernetes sidecar charms only.
```

*What triggers it?*

The requested container being ready.

The `pebble-ready` event doesn't guarantee the workload container is *still* up. For example, if you manually `kubectl patch` during (for example) `install`, then you may receive this event after the old workload is down but before the new one is up.
For this reason it's essential, even in `pebble-ready` event handlers, to catch [`ConnectionError`](https://ops.readthedocs.io/en/latest/reference/pebble.html#ops.pebble.ConnectionError) when using Pebble to make container changes. There is a [`Container.can_connect`()](https://ops.readthedocs.io/en/latest/reference/ops-testing.html#ops.testing.Container.can_connect) method, but note that this is a point-in-time check, so just because `can_connect()` returns `True` doesn’t mean it will still return `True` moments later. So, **code defensively** to avoid race conditions.

Moreover, as pod churn can occur at any moment, `pebble-ready` events can be received throughout any phase of a charm's lifecycle. Each container could churn multiple times, and they all can do so independently from one another. In short, the charm should make no assumptions at all about the moment in time at which it may or may not receive `pebble-ready` events, or how often that can occur. The fact that the charm receives a `pebble-ready` event indicates that the container has just become ready (for the first time, or again, after pod churn), therefore you typically will need to **reconfigure your workload from scratch** every single time.

This feature of `pebble-ready` events make them especially suitable for a [holistic handling pattern](https://ops.readthedocs.io/en/latest/explanation/holistic-vs-delta-charms.html).

*Which environment variables is it executed with?*

* `$JUJU_WORKLOAD_NAME` holds the name of the container to which the hook pertains.

*Who gets it*?

The charm responsible for the container to which the hook pertains.

(other-hooks)=
### Other hooks

(hook-config-changed)=
#### `config-changed`

*What triggers it?*

The `config-changed` hook always runs once immediately after the initial `install` hook and likewise after the `upgrade-charm` hook.

It also runs whenever:
* application configuration changes.
* when any IP address of the machine hosting the unit changes.
* when the trust value of the application changes.
* when recovering from transient unit agent errors.

*Which environment variables is it executed with?*

All the {ref}`generic environment variables <generic-environment-variables>`.

*Who gets it*?

When application config or trust has changed, all the units of an application for which the config has changed.
When the networking on a machine has changed, any units deployed to that machine.

(hook-install)=
#### `install`

*What triggers it?*

The `install` hook always runs once, and only once, before any other hook.

It is fired when Juju is done provisioning the unit.

The `install` event is emitted once per unit at the beginning of a charm's lifecycle. Associated callbacks should be used to perform one-time initial setup operations and prepare the unit to execute the application. Depending on the charm, this may include installing packages, configuring the underlying machine or provisioning cloud-specific resources.

Therefore, ways to cause `install` to occur are:
|   Scenario  | Example Command                          | Resulting Events                     |
| :-------: | -------------------------- | ------------------------------------ |
|  Create unit   | `juju deploy foo`<br>`juju add-unit foo`  | `install -> config-changed`|

Note:
- Typically, operations performed on {ref}`hook-install` should also be considered for {ref}`hook-upgrade-charm`.
- In some cases, the {ref}`config-changed <hook-config-changed>` hook  can be used instead of `install` and `upgrade-charm` because it is guaranteed to fire after both.

(hook-remove)=
#### `remove`

*What triggers it?*

The `remove` event is emitted only once per unit: when the Juju controller is ready to remove the unit completely. The `stop` event is emitted prior to this, and all necessary steps for handling removal should be handled there.

On Kubernetes charms, the `remove` event will occur on pod churn, when the unit dies. On machine charms, the stop event will be fired when a unit is put down.

|   Scenario   | Example Command                          | Resulting Events                     |
| :-------: | -------------------------- | ------------------------------------ |
|  Remove unit   | `juju remove-unit foo/0` (on machine) or <br> `juju remove-unit --num-units 1 foo` (on Kubernetes)  | `stop -> [relation/storage teardown] -> remove` |

Of course, removing an application altogether will result in these events firing on all units.

If the unit has any relations active or any storage attached at the time the removal occurs, these will be cleaned up before `stop`, and the order between the relation and storage hooks is not specified. This means the unit will receive `(*-relation-broken | *-storage-detaching) -> stop -> remove`.

The `remove` event is the last event a unit will ever see before going down, right after {ref}`hook-stop`. It is exclusively fired when the unit is in the {ref}`teardown phase <teardown-phase>`.

(hook-start)=
#### `start`

*What triggers it?*

A unit's initialization being complete.

This can occur:

- when the unit is being created
- (Kubernetes:) on pod churn
- (Kubernetes:) on cluster reboot
- on charm upgrades

Callback methods bound to the event should be used to ensure that the charm’s software is in a running state. Note that the charm’s software should be configured to persist in a started state without further intervention from Juju or an administrator.

In Kubernetes sidecar charms, Juju provides no ordering guarantees regarding `start` and `*-pebble-ready`.

*Which hooks can be guaranteed to have fired before it, if any?*?

The `config-changed` hook. (The `start` hook is fired immediately after.)

*Which environment variables is it executed with?*

*Who gets it*?

Any unit.

(hook-stop)=
#### `stop`

*What triggers it?*

The Juju controller being ready to destroy the unit.

This can occur:

- when the unit is being removed (whether explicitly or through the application as a whole being removed)
- (Kubernetes:) on pod churn

The `stop` hook is the  one-before-last  hook the unit will receive before being destroyed (the last one being `remove`).

```{note}
 When handling the `stop` event, charms should gracefully terminate all services for the supported application and update any relevant cluster/leader information to remove or update any data relating to the current unit. Additionally, the charm should ensure that the software will not automatically start again on reboot.

```

*Who gets it*?

Any unit.

(hook-update-status)=
#### `update-status`

*What triggers it?*

Nothing in particular -- this hooks is fired automatically by Juju at regular intervals (default: 5m; can be changed, e.g., `juju model-config update-status-hook-interval=1m`).

This event can be used to monitor the health of deployed charms and determine the status of long running tasks (such as package installation), updating the status message reported to Juju accordingly.

Historically, this hook was intended to allow authors to run code that gets the “health” of the application. However, health checks can also be specified via {ref}`pebble`.

Since the update-status interval is model-wide (not per application) and is set by the user (for example, it can be set to once per hour), charms should not rely on it for critical operations.

In integration tests, unless specifically testing the update-status hook, you may want to "disable" it so it doesn't interfere with the test. This can be achieved by setting the interval to e.g. 1h at the beginning of the test.

*Which hooks can be guaranteed to have fired before it, if any?*

As it is triggered periodically, the `update-status`  can happen in-between any other charm events.

By default, the `update-status` event is triggered by the Juju controller at 5-minute intervals.

(hook-upgrade-charm)=
#### `upgrade-charm`

*What triggers it?*

The `upgrade-charm` hook always runs once immediately after the charm directory contents have been changed by an unforced charm upgrade operation, and *may* do so after a forced upgrade; but will *not* be run after a forced upgrade from an existing error state. (Consequently, neither will the `config-changed` hook that would ordinarily follow the `upgrade-charm`.

The event is emitted after the new charm code has been unpacked - therefore this event is handled by the callback method bound to the event in the new codebase.

The associated callback should be used to reconcile the current state written by an older version into whatever form is required by the current charm version. An example of a reconciliation that needs to take place is to migrate an old relation data schema to a new one.

```{important}

- Typically, operations performed on `upgrade-charm` should also be considered for {ref}`hook-install`.
- In some cases, the {ref}`hook-config-changed` hook can be used instead of `install` and `upgrade-charm` because it is guaranteed to fire after both.
- Note that you cannot upgrade a Charmhub charm to the same version. However, upgrading a local charm from path works (and goes through the entire upgrade sequence) even if the charm is exactly the same.

```

|  Scenario | Example command | Resulting events |
|:-:|-|-|
|Upgrade Kubernetes charm | `juju refresh` | `stop` (old charm) -> `upgrade-charm` (new charm) -> `config-changed` -> `start` -> `*-pebble-ready`|
|Upgrade machine charm | `juju refresh` | `upgrade-charm` -> `config-changed` -> `start`|
|Attach resource | `juju attach-resource foo bar=baz` | (same as upgrade) |

```{important}

An upgrade does NOT trigger any relation hooks (unless relation data is intentionally modified in one of the upgrade sequence hooks).
```

*Who gets it*?

Any unit.

## Hook and action environment variables

### `<environment variable(s) specific to a hook (kind) or action>`

See the documentation for the relevant hook or action.

(generic-environment-variables)=
### Generic environment variables

* `PATH` is the usual Unix path, prefixed by a directory containing command line tools through which the hooks can interact with Juju.
* `JUJU_CHARM_DIR` holds the path to the charm directory.
* `JUJU_HOOK_NAME` holds the name of the currently executing hook.
* `JUJU_UNIT_NAME` holds the name of the local unit.
* `JUJU_CONTEXT_ID`, `JUJU_AGENT_SOCKET_NETWORK` and `JUJU_AGENT_SOCKET_ADDRESS` are used by the hook commands to connect to the local agent.
* `JUJU_API_ADDRESSES` holds a space separated list of Juju API addresses.
* `JUJU_MODEL_UUID` holds the UUID of the current model.
* `JUJU_MODEL_NAME` holds the human friendly name of the current model.
* `JUJU_PRINCIPAL_UNIT` holds the name of the principal unit if the current unit is a subordinate.
* `JUJU_MACHINE_ID` holds the ID of the machine on which the local unit is running.
* `JUJU_AVAILABILITY_ZONE` holds the cloud's availability zone where the machine has been provisioned.
* `CLOUD_API_VERSION` holds the API version of the cloud endpoint.
* `JUJU_VERSION` holds the version of the agent for the local unit.
* `JUJU_CHARM_HTTP_PROXY` holds the value of the `juju-http-proxy` model config attribute.
* `JUJU_CHARM_HTTPS_PROXY` holds the value of the `juju-https-proxy` model config attribute.
* `JUJU_CHARM_FTP_PROXY` holds the value of the `juju-ftp-proxy` model config attribute.
* `JUJU_CHARM_NO_PROXY` holds the value of the `juju-no-proxy` model config attribute.
