---
myst:
  html_meta:
    description: "Juju script operations and per-target tasks, including shell command targets, results, retention and cancellation."
---

(script)=
# Script

```{ibnote}
See also: {ref}`Juju CLI | Manage actions <manage-actions>`
```

```{ggarch}
:file: ../juju.ggarch
:view: script-operation-tasks
:caption: Juju tracks one script request as an operation. Each execution has a separate task ID. This request produces two tasks.
:alt: The highlighted script leads to one operation, ID 21. The operation has two tasks, IDs 22 and 23.
```

In Juju, a script is code that Juju can run on a {ref}`compute resource <resource-compute>` as a charm {ref}`action <action>` or a shell command. An {ref}`operation <operation>` records a request to run the script; a {ref}`task <task>` tracks the work for one target.

(task)=
## Script task

In Juju, a task records work queued for one target. A charm action targets a {ref}`unit <unit>`; a shell command can also target a {ref}`machine <machine>`. Use the task ID to check whether the work is still queued, ran, or failed before execution.

(operation)=
## Script operation

In Juju, an operation groups the tasks that Juju queues for one script request in a {ref}`model <model>`. An operation can have no tasks if none of its targets get a task. A refusal before Juju records the operation leaves no operation ID.

Operation and task IDs for new requests come from the same model counter. Use the ID Juju returns for the object you want to inspect; a task ID cannot be inferred from its operation ID.

(queuing-shell-commands)=
## Queuing shell commands

A shell command request can target individual units, an application's leader, all units of selected applications, or machines. For an application target, Juju selects the application's units at enqueue time. Units added later are not part of that operation.

If you target one or more applications and none has any units, Juju rejects the entire request, even if it also names valid unit or machine targets.

The all-machines target is available on machine models. Machine tasks run under the machine agent, which requests the `ubuntu` user by default. Unit tasks run in the target unit's hook context.

The controller rejects a command string that contains `juju-exec` or `juju-run`, even when the name is part of a longer string.

The controller refuses shell command requests when model changes are blocked. The operation and task IDs are available through the same lookup routes as for a charm action. For each task, the shell execution timeout applies when the agent starts the command; it does not include time spent in the queue.

The default machine-command lock is distinct from the unit agent's default lock for actions and hooks on the same host. The locks do not guarantee submission order.

**Who can do this:** A user with {ref}`model admin access <model-admin-access>`.

(listing-operations)=
## Listing operations

```{ibnote}
See also: {ref}`Juju CLI | List operations <list-operations>`
```

```{ggarch}
:file: ../juju.ggarch
:view: operation-status-filter
:caption: A status filter selects the whole operation when a task matches. In this example, the completed task matches, but the operation's displayed status is running because of the other task.
:alt: A completed-task filter selects a running operation with two tasks. One task is completed and the other is running; both are returned.
```

Listing operations shows requests and the work Juju queued for their targets. A status filter matches a task's state. When a task matches, Juju returns the whole operation and all its tasks, so an operation in the completed-task results can still be running. Juju calculates the {ref}`displayed operation status <inspecting-operations>` from all of its tasks.

Application, unit and machine filters match targets as alternatives. When a request combines a target filter and a status filter, the same task must match both. An action-name filter narrows the lookup to operations recorded for that charm action. Shell-command tasks are displayed as `juju-exec`, but their operations have no charm action name to match.

Juju returns charm-action and shell-command operations in ascending operation ID order. A page defaults to 50 operations and can be smaller, but cannot exceed 50. No matches produces an empty result.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>`.

(inspecting-operations)=
## Inspecting operations

```{ibnote}
See also: {ref}`Juju CLI | Show details about an operation <show-details-about-an-operation>`
```

An operation lookup by exact ID returns the operation's status and its tasks with their IDs and statuses. If the operation is not stored, the lookup fails.

Juju derives the operation status from its tasks. A running task takes precedence over an aborting task, which takes precedence over a pending task. If none of those states occurs, the precedence is `error`, `failed`, `cancelled`, then `completed`. An operation with no tasks reports `error`. If all tasks are `aborted`, the operation reports `pending`; check the task states before concluding that work is still queued.

To retrieve stored output such as results, stdout or stderr, {ref}`inspect the individual task <inspecting-tasks>` using its task ID.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>`.

(inspecting-tasks)=
## Inspecting tasks

```{ibnote}
See also: {ref}`Juju CLI | Show details about a task <show-details-about-a-task>`
```

A task lookup by exact ID returns the task's state, any diagnostic message, the progress messages available so far, and any stored output. Output from a charm action or a shell command can include stdout, stderr and the exit code. An action can also return named result values. The lookup fails if the task is not stored or its output cannot be read; a lookup error alone does not establish that the task is missing.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>`.

(watching-task-progress)=
## Watching task progress

```{ibnote}
See also: {ref}`Juju CLI | Show details about a task <show-details-about-a-task>`
```

A client can watch progress messages by task ID. The watch returns messages already recorded for that task and reports new ones as they arrive. It does not report task status or return stored output; use a {ref}`task lookup <inspecting-tasks>` for those. Watching an unknown task fails.

(retaining-operation-and-task-results)=
## Retaining operation and task results

Juju prunes operations and their tasks according to the model's retention settings. A positive {ref}`max-action-results-age <model-config-max-action-results-age>` sets an age limit measured from operation completion. Zero disables age-based pruning.

A positive {ref}`max-action-results-size <model-config-max-action-results-size>` triggers pruning when the estimated result size exceeds the setting. Juju selects the oldest completed operations first. Unfinished operations sort last but can still be selected. Zero disables size-based pruning.

Deleting a target unit or machine also removes its task records and makes their output unavailable. The operation remains if it still has tasks on other targets. If the deletion removes its last task, Juju removes the operation too.

Keep a copy of any output you need to retain. Once Juju removes a record, its ID no longer retrieves it.

(cancelling-tasks)=
## Cancelling tasks

```{ibnote}
See also: {ref}`Juju CLI | Cancel a task <cancel-a-task>`
```

Requesting cancellation does not confirm that the task stopped. {ref}`Inspect the task <inspecting-tasks>` to check its current state.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>` can request cancellation.

