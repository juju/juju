---
myst:
  html_meta:
    description: "Add, inspect, troubleshoot and remove units in a machine or Kubernetes model."
---

(manage-units)=
# How to manage units

```{ibnote}
See also: {ref}`Unit <unit>`
```

Use `juju status` to check the model and the actual names before acting on its units.

(add-a-unit)=
## Add a unit

```{ibnote}
See also: {ref}`Adding machine units <adding-machine-units>`, {ref}`Changing the Kubernetes unit count <changing-the-kubernetes-unit-count>`, {ref}`Placing a unit on a machine <placing-a-unit-on-a-machine>`
```

To add a unit, give the application name. For example:

```text
juju add-unit mysql
```

Use `-n` to add more than one, not to set the final count. Check status for the assigned names before repeating a request after an error.

```{ibnote}
See more: {ref}`command-juju-add-unit`, {ref}`command-juju-status`
```

On machines, use `--to` to {ref}`place the new units <placing-a-unit-on-a-machine>` or request a single new unit to {ref}`reuse compatible storage <attach-storage>`. On Kubernetes, do not pass either option. To set a final count instead, {ref}`control the number of units <control-the-number-of-units>`.

(control-the-number-of-units)=
## Control the number of units

```{ibnote}
See also: {ref}`Changing the Kubernetes unit count <changing-the-kubernetes-unit-count>`, {ref}`Selecting units at Kubernetes scale-down <selecting-units-at-kubernetes-scale-down>`
```

On machines, compare the current units with the total you want, then {ref}`add the difference <add-a-unit>` or {ref}`preview and remove named units <remove-a-unit>`.

Before reducing the count on Kubernetes, check which units the {ref}`scale-down rule <selecting-units-at-kubernetes-scale-down>` selects. Check that the retained units can serve the workload and back up needed data on the units that may depart.

To set a Kubernetes application named `mediawiki` to three units in total:

```text
juju scale-application mediawiki 3
juju status mediawiki
```

The reported scale acknowledges the desired count. Check the actual unit rows and their workload and agent states.

```{ibnote}
See more: {ref}`command-juju-scale-application`, {ref}`command-juju-status`
```

(show-the-status-of-a-unit)=
## Show the status of a unit

```{ibnote}
See also: {ref}`Finding units in model status <finding-units-in-model-status>`, {ref}`Unit names <unit-names>`, {ref}`Unit workload and agent status <unit-workload-and-agent-status>`, {ref}`Reporting unit workload status <reporting-unit-workload-status>`
```

To find units in the current model, inspect the `Unit` rows in status:

```text
juju status
```

This example shows the unit rows of a Kubernetes model:

```text
Model           Controller           Cloud/Region        Version  SLA          Timestamp
tutorial-model  tutorial-controller  microk8s/localhost  4.0.15   unsupported  12:10:16+02:00

App             Version                         Status  Scale  Charm           Channel  Rev  Address         Exposed  Message
mattermost-k8s  .../mattermost:v6.6.0-20.04...  active      1  mattermost-k8s  stable    21  10.152.183.185  no
postgresql-k8s  .../postgresql@ed0e37f          active      1  postgresql-k8s  stable     4                  no       Pod configured

Unit               Workload  Agent  Address       Ports     Message
mattermost-k8s/0*  active    idle   10.1.179.151  8065/TCP
postgresql-k8s/0*  active    idle   10.1.179.149  5432/TCP  Pod configured
```

Read `Workload` and `Agent` on the same row. The asterisk marks a reported leader. On machines, the `Machine` column identifies the host.

```{ibnote}
See more: {ref}`command-juju-status`
```

To inspect the current status of a particular unit, use a name from that model, for example `mysql/0`:

```text
juju status mysql/0
```

The filter can return related rows too. A missing row or a failed read does not confirm readiness.

If the unit's message identifies a hook failure, {ref}`diagnose the failed hook <diagnose-a-failed-unit-hook>` before deciding whether to retry it.

```{ibnote}
See more: {ref}`command-juju-status`
```

(find-the-leader-unit)=
## Find the leader unit

```{ibnote}
See also: {ref}`Unit leadership <unit-leadership>`, {ref}`Finding units in model status <finding-units-in-model-status>`
```

To find the current leader of an application named `mysql`, inspect its unit rows:

```text
juju status mysql
```

An asterisk after the name marks the reported leader. To filter for that unit, run `juju status mysql/leader`. If neither route identifies a leader, check again before targeting one. For `juju show-unit`, use the numbered name without the star.

```{ibnote}
See more: {ref}`command-juju-status`
```

(wait-for-a-unit-to-be-ready)=
## Wait for a unit to be ready

```{ibnote}
See also: {ref}`Initial unit status <initial-unit-status>`, {ref}`Starting a unit <starting-a-unit>`, {ref}`Unit workload and agent status <unit-workload-and-agent-status>`
```

To wait interactively for a particular unit, use the model and actual name you intend to monitor. For example, watch `mysql/0` in `production`:

```text
watch juju status -m production mysql/0
```

In the named unit's row, check that the workload shows `active` and the agent shows `idle`. Press `Ctrl+C` when the unit shows both states. The target count and the application's status describe the application, not that unit.

```{ibnote}
See more: {ref}`command-juju-status`
```

To inspect the two fields in structured output for a principal named `mysql/0`:

```text
juju status mysql/0 --format=json
```

Under `applications.mysql.units["mysql/0"]`, check `workload-status.current` and `juju-status.current`. For a subordinate, read its entry under the principal's `subordinates`. Repeat the read while waiting; require success and the expected unit key.

```{ibnote}
See more: {ref}`command-juju-status`
```

(investigate-a-waiting-unit)=
## Investigate a waiting unit

```{ibnote}
See also: {ref}`Initial unit status <initial-unit-status>`, {ref}`Machine status details <machine-status-details>`
```

If a unit shows `waiting for machine`, find its host in `juju status`; for a subordinate, use the principal's machine. Query that machine, for example:

```text
juju show-machine 0 --format=json
```

Compare `machine-status` (instance) with `juju-status` (machine agent). For a nested machine, find its ID under the parent's `containers` map. The unit's waiting message does not identify which part is delayed.

```{ibnote}
See more: {ref}`command-juju-status`, {ref}`command-juju-show-machine`
```

(view-details-about-a-unit)=
## View details about a unit

```{ibnote}
See also: {ref}`Inspecting units <inspecting-units>`, {ref}`Reporting a unit workload version <reporting-a-unit-workload-version>`
```

To inspect one unit, supply its numbered name, for example:

```text
juju show-unit mysql/0
```

The YAML report is keyed by unit name. Read `life` separately from the workload version. The charm URL is the application's, not proof that this unit finished a refresh.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```

To compare two units, pass their names as separate arguments and select JSON:

```text
juju show-unit mysql/0 wordpress/1 --format=json
```

If one name fails, the CLI prints no partial report. Check the names, then request the units still present.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```

(inspect-relation-data-for-a-unit)=
## Inspect relation data for a unit

```{ibnote}
See also: {ref}`Relation data in unit details <relation-data-in-unit-details>`
```

To inspect relation data at one local endpoint, use a name declared by the unit's charm. For example, for `mysql/0` and its `db` endpoint:

```text
juju show-unit mysql/0 --endpoint db
```

Use `--related-unit` to narrow the unit entries by numbered name, or `--app` to omit the unit entries. With `--app`, JSON can still show an unpopulated `local-unit` object; its `in-scope` value does not tell you whether the unit joined.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```

(identify-a-subordinate-unit)=
## Identify a subordinate unit

```{ibnote}
See also: {ref}`Principal and subordinate units <principal-and-subordinate-units>`, {ref}`Retiring subordinate units <retiring-subordinate-units>`
```

To identify a subordinate, inspect the principal application, for example `mysql`:

```text
juju status mysql
```

Match the indented subordinate row to its principal, not to every unit on that machine. Before removing a relation to retire a subordinate, check the affected principals and whether another qualifying relation remains. {ref}`Remove the intended relation <command-juju-remove-relation>` and check the affected unit rows.

```{ibnote}
See more: {ref}`command-juju-status`
```

(list-a-unit-s-resources)=
(list-a-units-resources)=
## List a unit's resources

```{ibnote}
See also: {ref}`Charm resources in use by a unit <charm-resources-in-use-by-a-unit>`
```

Use a numbered name from model status, for example:

```text
juju resources mysql/0
```

Check the `Revision` column. A `-` does not show that the unit used the resource; the command can list application resources without verifying the unit name.

```{ibnote}
See more: {ref}`command-juju-resources`
```

(list-secrets-owned-by-a-unit)=
## List secrets owned by a unit

```{ibnote}
See also: {ref}`Listing secrets by owner <listing-secrets-by-owner>`
```

To find secrets owned by a unit such as `mysql/0`, give the owner tag, not the slash-separated name:

```text
juju secrets --owner unit-mysql-0 --format yaml
```

The returned `owner` is `mysql/0`. This lists metadata, not secret contents or secrets merely granted to the unit.

```{ibnote}
See more: {ref}`command-juju-secrets`
```

(find-a-unit-on-its-host)=
## Find a unit on its host

```{ibnote}
See also: {ref}`Unit agents on machines <unit-agents-on-machines>`, {ref}`Unit containers on Kubernetes <unit-containers-on-kubernetes>`, {ref}`SSH server targets <ssh-server-targets>`
```

`````{tabs}

````{tab} Kubernetes
To open a shell for a Kubernetes unit through the default SSH jump route, you need {ref}`model admin access <user-access-model-admin>` or {ref}`controller superuser access <user-access-controller-superuser>`. Use the unit name, for example to reach the charm container of `mediawiki/0`:

```text
juju ssh mediawiki/0
```

To reach a workload container instead, pass `--container` with its actual name.

```{ibnote}
See more: {ref}`command-juju-ssh`
```

````

````{tab} Machines
To find the host of a machine unit, inspect its details, for example:

```text
juju show-unit mysql/0
```

Use the machine ID in the result for {ref}`machine access <access-a-machine-via-ssh>`.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```
````

`````

(diagnose-a-failed-unit-hook)=
## Diagnose a failed unit hook

```{ibnote}
See also: {ref}`Running unit hooks <running-unit-hooks>`, {ref}`Resolving unit hook errors <resolving-unit-hook-errors>`
```

To diagnose a failed hook, inspect the named unit and its recent status changes, for example:

```text
juju status mysql/0
juju show-status-log mysql/0
```

An agent hook error can appear as workload `error` alongside agent `idle`. Read the message to identify the hook.

```{ibnote}
See more: {ref}`command-juju-status`, {ref}`command-juju-show-status-log`
```

To follow log messages for the failing unit, filter by its name:

```text
juju debug-log --include mysql/0
```

Stop with `Ctrl+C` when you have the failure context. This is a log stream, not status history.

```{ibnote}
See more: {ref}`command-juju-debug-log`
```

If the cause is a shared setting, {ref}`configure the application <configure-an-application>` rather than the unit. To change charm revision, {ref}`refresh the application <upgrade-an-application>`. After correcting the cause, {ref}`mark the unit error as resolved <mark-unit-errors-as-resolved>`.

(mark-unit-errors-as-resolved)=
## Mark unit errors as resolved

```{ibnote}
See also: {ref}`Resolving unit hook errors <resolving-unit-hook-errors>`
```

After diagnosing and correcting the cause, ask the agent to retry the failed hook. For example, for `myapp/0`:

```text
juju resolved myapp/0
juju status myapp/0
```

The first command records an instruction without waiting for the hook. For multiple units, pass their names as separate arguments. Check any reported errors and the status of each named unit before retrying.

```{ibnote}
See more: {ref}`command-juju-resolved`, {ref}`command-juju-status`
```

Use `--no-retry` only if it is safe for the charm to continue without completing the failed hook. For example:

```text
juju resolved myapp/0 --no-retry
```

Skipping does not repair the underlying problem.

```{ibnote}
See more: {ref}`command-juju-resolved`
```

Use `--all` without names only after checking that retry is appropriate for every unit with a stored agent error in the selected model. For example:

```text
juju resolved -m production --all
```

No matches is a successful request; check unit status to assess recovery.

```{ibnote}
See more: {ref}`command-juju-resolved`
```

(remove-a-unit)=
## Remove a unit

```{ibnote}
See also: {ref}`Removing named machine units <removing-named-machine-units>`, {ref}`Selecting units at Kubernetes scale-down <selecting-units-at-kubernetes-scale-down>`, {ref}`Machine retirement after unit removal <machine-retirement-after-unit-removal>`
```

Choose the procedure for the unit's model type.

```{warning}
Before reducing scale or removing a named unit, {ref}`check storage ownership and backing <choose-which-storage-to-keep>` and back up needed data outside the host. Data stored only on a machine can be lost when the machine retires with its last unit. Neither a detachment forecast nor forced removal protects that data.
```

`````{tabs}

````{tab} Kubernetes
On Kubernetes, pass the application name and the number of units to remove. Juju selects the units. The CLI rejects `--dry-run` and `--destroy-storage` in this model type. For example, to run one fewer unit:

```text
juju remove-unit postgresql --num-units 1
```

To set a desired final count instead, {ref}`scale the application <control-the-number-of-units>`. Check the actual units in status; the reply gives the new desired count.

```{ibnote}
See more: {ref}`command-juju-remove-unit`, {ref}`command-juju-status`
```
````

````{tab} Machines
On machines, select the numbered principal unit in model status. To retire a subordinate, {ref}`check its principal and relations <identify-a-subordinate-unit>` instead. Preview the removal in the intended model, for example for `postgresql/2`:

```text
juju remove-unit --dry-run postgresql/2
```

Check every predicted detachment and removal. The preview can list non-detachable storage for removal even without `--destroy-storage`. If you want Juju to destroy storage owned by the unit, include `--destroy-storage` in the preview and review the changed list. Stop if the preview fails or does not match your intent.

```{ibnote}
See more: {ref}`command-juju-remove-unit`
```

Use the model, names and storage choice you previewed. Without `--dry-run` the request can take effect immediately. The CLI asks for confirmation if the {ref}`mode <model-config-mode>` setting requires prompts or the CLI cannot read it; `--no-prompt` suppresses that check. For the ordinary single-unit example:

```text
juju remove-unit postgresql/2
```

{ref}`Check whether the unit has gone <check-whether-a-unit-has-gone>` before repeating the request. Use `--force` only if you can tolerate removal before shutdown or detachment completes.

```{ibnote}
See more: {ref}`command-juju-remove-unit`
```

For a batch, preview the full list of actual names first. If the forecast succeeds and matches your intent, pass the same names as separate arguments. For example:

```text
juju remove-unit mediawiki/1 mediawiki/3 mediawiki/5 mysql/2
```

After a batch error, check every unit: other removals may already be in progress. To retire the application itself, {ref}`remove the application <remove-an-application>`.

```{ibnote}
See more: {ref}`command-juju-remove-unit`
```
````

`````

(check-whether-a-unit-has-gone)=
## Check whether a unit has gone

```{ibnote}
See also: {ref}`Scheduling unit removal <scheduling-unit-removal>`, {ref}`Stopping a unit <stopping-a-unit>`, {ref}`Deleting a unit <deleting-a-unit>`, {ref}`Inspecting units <inspecting-units>`, {ref}`Retiring subordinate units <retiring-subordinate-units>`, {ref}`Removing unit-owned secrets <removing-unit-owned-secrets>`
```

To follow ordinary removal of a known machine unit, monitor the application in the intended model. For example, after requesting removal of `mysql/2` from `production`:

```text
watch juju status -m production mysql
```

Check the actual unit rows. Stop with `Ctrl+C` when `mysql/2` is no longer listed or when you need to investigate a failure.

```{ibnote}
See more: {ref}`command-juju-status`
```

To distinguish a dying record from an absent unit, query the same name and model, for example:

```text
juju show-unit -m production mysql/2
```

While the record exists, inspect `life`. A not-found result for that name confirms it is absent in that model; a failed connection does not. Neither a missing row nor a deleted unit proves that cloud storage was erased.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```
