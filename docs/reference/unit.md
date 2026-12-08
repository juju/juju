---
myst:
  html_meta:
    description: "Unit names, placement, leadership, status, hooks and removal in machine and Kubernetes models."
---

(unit)=
# Unit

```{ibnote}
See also: {ref}`Juju CLI | Manage units <manage-units>`, {ref}`Terraform Provider for Juju | Manage units <tfjuju:manage-units>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Named units of an application
:caption: A unit is one individually named instance of an application. Here database is the application; database/0 and database/1 are two units of it.
:alt: One box labelled Application: database contains two highlighted boxes labelled Unit: database/0 and Unit: database/1.
```

In Juju, a unit is a named instance of a deployed {ref}`application <application>`. The application's {ref}`charm <charm>` manages one workload member through each unit. You can use a {ref}`unit name <unit-names>` to look up that member's {ref}`workload and agent status <unit-workload-and-agent-status>`.

On machines you can {ref}`remove an independently deployed unit by name <removing-named-machine-units>`. On Kubernetes you {ref}`change the application's unit count <changing-the-kubernetes-unit-count>` and Juju selects the units.

(unit-names)=
## Unit names

```{ibnote}
See also: {ref}`Juju CLI | Show the status of a unit <show-the-status-of-a-unit>`
```

A unit name identifies one instance in its model: the application name, a slash and a decimal number without leading zeroes, such as `mysql/0`. The number is not a machine ID. During the lifetime of a machine application, Juju allocates numbers in sequence from zero; removing a unit does not free its number for the next addition. For an ordered Kubernetes pod, Juju takes the number from the numeric suffix of the pod name and records the pod ID separately.

A {ref}`leader selector <unit-leadership>` can resolve to a different unit on the next request. It is not another unit name. A {ref}`secret owner filter <listing-secrets-by-owner>` identifies an owner, not a different instance.

(unit-agents-on-machines)=
## Unit agents on machines

```{ibnote}
See also: {ref}`Juju CLI | Find a unit on its host <find-a-unit-on-its-host>`
```

The machine agent starts a set of workers for each hosted unit. Two units can share a machine without sharing a unit agent or needing two system services. A {ref}`machine placement <placing-a-unit-on-a-machine>` determines the host, not the unit number. Unit workers run inside the machine agent process.

(unit-containers-on-kubernetes)=
## Unit containers on Kubernetes

```{ibnote}
See also: {ref}`Juju CLI | Find a unit on its host <find-a-unit-on-its-host>`
```

The charm container and the configured workload containers share a pod. Each workload container has its own name, image and Pebble process; it is not another unit. Changing capacity means {ref}`scaling the Kubernetes application <changing-the-kubernetes-unit-count>`, not placing another unit on a machine.

(principal-and-subordinate-units)=
## Principal and subordinate units

```{ibnote}
See also: {ref}`Juju CLI | Identify a subordinate unit <identify-a-subordinate-unit>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Unit and principal on a machine
:caption: A subordinate unit belongs to one principal, even when several principals share a machine. Here database/0 has monitor/5 and database/1 has monitor/9; the unit numbers do not determine the pairing.
:alt: One machine contains two principal units, database/0 and database/1. Arrows labelled has connect database/0 to the subordinate unit monitor/5 and database/1 to the subordinate unit monitor/9.
```

A principal unit can run on its own. A subordinate unit runs alongside one principal on the same {ref}`machine <machine>`. When the principal joins a {ref}`container-scoped relation <subordinate-relation>` to the subordinate application (enters scope), Juju creates its subordinate unit or reuses the live one already associated with that principal and application. If a unit of another subordinate application joins, Juju still uses the underlying principal to find the pair. A dying or dead subordinate blocks its replacement until its record is gone.

Two principals on one machine can each have a subordinate from the same application. Unit numbers do not pair them; use the principal's status rows. If replacement is blocked, check the previous subordinate's life and the unit agent's log. Creating the relation does not report this refusal: the agent encounters it later when it tries to enter scope, and retries.

**Who can do this:** The controller creates or reuses the subordinate when the unit enters scope.

(leader-unit)=
(unit-leadership)=
## Unit leadership

```{ibnote}
See also: {ref}`Juju CLI | Find the leader unit <find-the-leader-unit>`
```

At most one unit holds an application's renewable leadership claim. Unit agents compete for the claim and its holder renews it. No number, including zero, designates a leader. An installed unit that newly accepts leadership queues `leader-elected`; it does not start acceptance while dying or while an incompatible operation is in progress.

A client that supports a leader selector can address a {ref}`charm action <action-execution>` to the current holder. The leader can {ref}`report application status <reporting-application-status>`. A charm can {ref}`query local leadership <hook-command-is-leader>`; a failed query is not a negative answer.

If no unit holds the claim, a direct lookup has no holder to return. Check status again before targeting a leader.

**Who can do this:** Unit agents claim leadership; a user with at least {ref}`model read access <user-access-model-read>` can look up the holder.

(adding-machine-units)=
## Adding machine units

```{ibnote}
See also: {ref}`Juju CLI | Add a unit <add-a-unit>`, [Terraform Provider for Juju | Control the number of units](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-units/#control-the-number-of-units)
```

The controller creates a positive number of units for an existing, live machine application and returns their assigned names. The first units of an application come from deployment. The controller applies {ref}`machine placements <placing-a-unit-on-a-machine>` in order, at most one per unit. To reuse storage, supply existing {ref}`storage instance IDs <storage-names-and-instance-ids>` in the same model for a single new unit. Repeated IDs designate one attachment. This differs from {ref}`attaching storage to an existing unit <attaching-storage-to-a-unit>`.

The controller creates the units together, then records status history. If recording history fails, inspect the application before adding again: the units may already exist.

The controller refuses the machine add operation on Kubernetes. Change the {ref}`Kubernetes unit count <changing-the-kubernetes-unit-count>` there.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`, when the model allows changes.

(changing-the-kubernetes-unit-count)=
## Changing the Kubernetes unit count

```{ibnote}
See also: {ref}`Juju CLI | Control the number of units <control-the-number-of-units>`, {ref}`Juju CLI | Add a unit <add-a-unit>`, [Terraform Provider for Juju | Control the number of units](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-units/#control-the-number-of-units)
```

In a Kubernetes model, a scale change sets a new desired unit count or adjusts the previous target. A decrease cannot exceed the previous target, and the controller application must retain at least one unit. Existing storage cannot be attached as part of the change. The reply acknowledges the desired count; the provisioner reconciles replicas, storage and unit records separately.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`, when the model allows changes.

(selecting-units-at-kubernetes-scale-down)=
### Selecting units at Kubernetes scale-down

```{ibnote}
See also: {ref}`Juju CLI | Control the number of units <control-the-number-of-units>`, {ref}`Juju CLI | Remove a unit <remove-a-unit>`
```

Juju sorts the existing unit numbers and takes the highest numbers up to the target count. It marks live units with numbers below that range for removal. For example, reducing five live units numbered 0–4 to three selects 0 and 1, even if one is leader. The threshold uses the actual numbers, including gaps; clients cannot choose individual units. A target of zero selects all live units. On an ordered StatefulSet, Juju waits for the selected units to die, requests deletion, and reconciles the replica count and start ordinal after the records are gone.

(finding-units-in-model-status)=
## Finding units in model status

```{ibnote}
See also: {ref}`Juju CLI | Show the status of a unit <show-the-status-of-a-unit>`, {ref}`Juju CLI | Find the leader unit <find-the-leader-unit>`
```

Full status finds applications, units and machines in the selected model. An application match includes its units. A unit match can include its principal, subordinates, their applications and the hosting machine or parent. A leader selector matches the reported holder if known. If the leadership lookup fails, the controller can still return status without identifying the leader.

During a refresh, status can report a unit charm different from the application's charm. A successful read with no matching unit is not evidence that the unit is ready.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.

(initial-unit-status)=
## Initial unit status

```{ibnote}
See also: {ref}`Juju CLI | Investigate a waiting unit <investigate-a-waiting-unit>`
```

A new unit has an allocating agent and a waiting workload. Juju supplies the message `waiting for machine` on machines and `installing agent` on Kubernetes. At initialisation the unit agent changes either initial waiting message to `agent initialising` if it is still current. A reader need not see every transition. The machine message alone does not identify a provisioning failure; the {ref}`machine details <machine-status-details>` distinguish instance state from agent state.

(unit-workload-and-agent-status)=
## Unit workload and agent status

```{ibnote}
See also: {ref}`Juju CLI | Show the status of a unit <show-the-status-of-a-unit>`, {ref}`Juju CLI | Wait for a unit to be ready <wait-for-a-unit-to-be-ready>`
```

Workload status describes the service; agent status describes the unit agent. Neither is the unit's life. A stored agent error appears as workload `error` with the agent's message and agent `idle`. An absent agent normally appears `lost`, except during allocation. Loss of presence can make the workload `unknown`, but does not mask `error` or `terminated`.

On Kubernetes, apart from the agent-error override, a terminated, blocked or maintenance workload keeps its workload status subject to presence. A blocked pod can override other workload values, a waiting pod can override active, and a running pod can replace the initial waiting message. The {ref}`application display status <application-display-status>` need not match any particular unit.

(inspecting-units)=
## Inspecting units

```{ibnote}
See also: {ref}`Juju CLI | View details about a unit <view-details-about-a-unit>`, {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

A unit's details describe the individual instance: its lifecycle state and the workload version its charm reports. A unit tag selects one instance. An application tag selects the units with local or Charmhub charms in an application that is not dead; there may be none. If a target is missing or invalid, the controller returns an error for that item and continues with the others. If the controller cannot read leadership at the outset, the whole lookup fails.

The charm URL comes from the application; use {ref}`model status <finding-units-in-model-status>` to detect a unit on a different charm. Machine unit details include the machine and distinct opened port ranges, not their endpoint grouping. A public address can be absent. For a pod, details can include its provider ID, address and ports. Neither address nor ports prove that a connection succeeds.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>`.

(relation-data-in-unit-details)=
## Relation data in unit details

```{ibnote}
See also: {ref}`Juju CLI | Inspect relation data for a unit <inspect-relation-data-for-a-unit>`
```

The controller looks up relations of the queried unit's application. For a local relation between two applications, the application settings are from the queried side and the unit settings from the counterpart. In a peer relation the units belong to the same application. A listed unit with no relation membership is out of scope; an in-scope unit can have no settings. This is a snapshot, not a stream of changes received by the unit agent.

(running-unit-hooks)=
## Running unit hooks

```{ibnote}
See also: {ref}`Juju CLI | Diagnose a failed unit hook <diagnose-a-failed-unit-hook>`
```

For a selected hook the unit agent prefers the charm dispatcher to an individual hook script. With neither handler it skips the hook; if the handler runs and fails, the agent reports the failure. The {ref}`hook environment <generic-environment-variables>` identifies the local unit and model. A {ref}`machine lock interval <machine-lock-log-timings>` is not the handler's running time.

**Who can do this:** The unit agent, running the charm.

(starting-a-unit)=
## Starting a unit

```{ibnote}
See also: {ref}`Juju CLI | Wait for a unit to be ready <wait-for-a-unit-to-be-ready>`
```

The unit agent uses the charm's startup hooks to get a unit ready to run its workload. The agent can handle storage, leadership or relation events between the startup hooks. Check {ref}`workload and agent status <unit-workload-and-agent-status>` to assess readiness; completing the hook sequence alone does not establish that the workload is ready.

The agent selects the {ref}`install hook <hook-install>` for an uninstalled unit that has not started. Changes to effective application configuration, trust or addresses can select `config-changed`. Committing `config-changed` queues `start` if the unit has not started.

**Who can do this:** The unit agent.

(reporting-unit-workload-status)=
## Reporting unit workload status

```{ibnote}
See also: {ref}`Juju CLI | Show the status of a unit <show-the-status-of-a-unit>`
```

The charm can report maintenance, blocked, waiting or active with an optional message for its own unit. The unit agent requests the write when the charm reports it, not only after a hook succeeds. The later {ref}`displayed workload status <unit-workload-and-agent-status>` also reflects what Juju knows about the agent and pod.

**Who can do this:** The charm running on the reporting unit; leadership is not required.

(reporting-a-unit-workload-version)=
## Reporting a unit workload version

```{ibnote}
See also: {ref}`Juju CLI | View details about a unit <view-details-about-a-unit>`
```

A workload version report updates the reporting unit and its application, not sibling units. The application version alone therefore cannot show that all units run the same software.

**Who can do this:** The charm running on the reporting unit.

(resolving-unit-hook-errors)=
## Resolving unit hook errors

```{ibnote}
See also: {ref}`Juju CLI | Mark unit errors as resolved <mark-unit-errors-as-resolved>`
```

A client can ask agents to retry a failed hook or skip it. The controller requires a stored agent error, not a workload that is merely blocked. For named units, it records each instruction independently. A missing or non-error unit does not undo successes elsewhere in the list. The client must choose names or the whole model. Model-wide resolution selects units with a stored agent error in one transaction; no matches is a success.

On the failed-hook path the agent clears the instruction and retries or skips as requested. Without an instruction it can retry on its configured timer. A forced charm upgrade to a changed charm can take precedence. Acceptance does not establish that a repair worked.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`, when the model allows changes.

(removing-named-machine-units)=
## Removing named machine units

```{ibnote}
See also: {ref}`Juju CLI | Remove a unit <remove-a-unit>`
```

A client names one or more principal units in a machine model. The controller refuses a missing application or unit, and refuses subordinates even with force. To retire a subordinate, check its principal and {ref}`qualifying relations <retiring-subordinate-units>` before removing a relation. On Kubernetes, change the {ref}`desired unit count <changing-the-kubernetes-unit-count>` instead.

A preview checks the same targets and classifies attached storage without scheduling removal. By default it predicts detachment for model-owned storage and destruction for non-detachable storage, including instances of undetermined ownership. If the client requests storage destruction, the preview lists all classified storage for removal. A forecast is neither a backup nor proof of physical disposal.

On a real request the controller {ref}`schedules unit removal <scheduling-unit-removal>` separately for each valid name, even after another item fails. Check every result before repeating a batch. Removing the last unit leaves its application in the model; the {ref}`machine may also retire <machine-retirement-after-unit-removal>`.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>`, when the model allows removals (including for preview).

(retiring-subordinate-units)=
## Retiring subordinate units

```{ibnote}
See also: {ref}`Juju CLI | Identify a subordinate unit <identify-a-subordinate-unit>`, {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

A subordinate requests its own removal when no non-dying container-scoped relation to its principal's application remains. Removing any one relation is not sufficient if another qualifies. A dying principal also requests removal of its subordinates when processing an alive container-scoped relation, or an alive relation whose scope it no longer tracks.

**Who can do this:** The subordinate or principal unit agent.

(scheduling-unit-removal)=
## Scheduling unit removal

```{ibnote}
See also: {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Ordinary unit removal
:caption: A removal reply acknowledges the request, not the disappearance of the unit. In this example the client receives its reply before the unit agent acts. Other orderings are possible: the controller checks relation membership, storage attachments and subordinates, not the delivery of the reply or completion of every hook.
:alt: A client requests removal of a started principal unit and the controller marks it dying and replies. Separately, the unit agent handles relation departure and shutdown hooks, and the controller checks scopes, attachments and subordinates before deleting the unit record.
```

The controller marks an alive unit dying, advances its storage attachments and, when requested, unit-owned storage. It commits these changes before scheduling the removal jobs. A scheduling error does not restore the previous life. Inspect the unit before repeating the request. An acknowledgement does not mean the unit has disappeared.

An API client that specifies a positive maximum wait on a forced request allows ordinary removal first, then schedules forced cleanup. Zero schedules forced work without that interval; omitting the maximum on named removal also gives zero. Neither sets a deadline for disappearance.

**Who can do this:** The controller schedules cleanup after it accepts a user's {ref}`removal request <removing-named-machine-units>` or starts retiring the unit with its application.

(stopping-a-unit)=
## Stopping a unit

```{ibnote}
See also: {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

On ordinary departure the dying unit agent handles relation work before selecting a shutdown hook. It selects {ref}`stop <hook-stop>` if the unit started and has not stopped, and {ref}`remove <hook-remove>` if the charm was installed and has not been removed. A unit that never started need not run `stop`. After committing `remove`, the agent stops selecting hooks for the unit. Force does not guarantee that either handler runs.

**Who can do this:** The dying unit agent.

(deleting-a-unit)=
## Deleting a unit

```{ibnote}
See also: {ref}`Juju CLI | Check whether a unit has gone <check-whether-a-unit-has-gone>`
```

The unit agent can mark a dying unit `dead` while relation memberships or storage attachments remain. If the unit is still dying when the ordinary removal worker reaches it, the worker waits for those records to clear before marking it dead.

Before deleting the unit record, ordinary removal checks for remaining relation memberships, storage attachments and subordinates. Workload status is not a deletion gate. A dead unit can still have a record; once deleted it no longer has unit details.

Force can bypass the ordinary transition and delete the unit's storage attachment records without waiting for detachment. The controller marks remaining live filesystem and volume attachments and volume attachment plans on that unit's host as dying for separate cleanup. Unit deletion does not confirm detachment or physical erasure.

Force cannot delete an alive unit or preserve relation scopes through deletion. The controller leaves remaining scopes and revokes leadership. It also removes {ref}`unit-owned secrets <removing-unit-owned-secrets>` and the unit's {ref}`task <task>` records. It removes the {ref}`operation <operation>` record when no tasks remain, so retain any needed results before removing the unit.

**Who can do this:** The controller removal worker.
