---
myst:
  html_meta:
    description: "Learn how to list, run, and manage Juju actions for deployed applications. Complete guide to working with charm-defined actions."
---

(manage-actions)=
# How to manage actions

```{ibnote}
See also: {ref}`action`
```

(list-all-actions)=
## List all actions

```{ibnote}
See also: {ref}`finding-action-definitions`
```

To find out which actions a deployed application offers, pass its application name to `juju actions`. For an application named `git`:

```text
juju actions git
```

The table gives each action's name and short description. To check the arguments an action accepts, list the schema for each action on that application:

```text
juju actions git --schema --format yaml
```

If the deployed charm defines `add-repo` with a required `repo` string, its schema includes:

```text
add-repo:
  additionalProperties: false
  description: Create a git repository.
  properties:
    repo:
      description: Name of the git repository.
      type: string
  required:
  - repo
  title: add-repo
  type: object
```

```{ibnote}
See more: {ref}`command-juju-actions`
```

(show-details-about-an-action)=
## Show details about an action

```{ibnote}
See also: {ref}`finding-action-definitions`
```

To check an action's description and top-level arguments, pass the deployed application's name and the action name. For an application named `postgresql` that defines a `backup` action:

```text
juju show-action postgresql backup
```

For nested arguments or validation rules, {ref}`list the full schema <list-all-actions>`.

```{ibnote}
See more: {ref}`command-juju-show-action`
```

(run-an-action)=
## Run an action

```{ibnote}
See also: {ref}`queuing-actions`
```

To queue a backup and get its IDs without waiting, use an existing unit whose application defines a `backup` action that takes no required parameters. For unit `mysql/3`:

```text
juju run mysql/3 backup --background
```

Keep the operation ID to {ref}`inspect the request <show-details-about-an-operation>`. Check that the output includes a task ID for the unit you intended, then use that ID to {ref}`read the unit's result <show-details-about-a-task>`.

If the action takes parameters, {ref}`check its schema <list-all-actions>`, then pass `key=value` arguments or a YAML parameter map with `--params`.

```{ibnote}
See more: {ref}`command-juju-run`
```

(manage-action-tasks)=
## Manage action tasks

```{ibnote}
See also: {ref}`task`
```

(show-details-about-a-task)=
### Show details about a task

```{ibnote}
See also: {ref}`inspecting-tasks`
```

To read a task's status and any stored output, pass the task ID returned by `juju run` or `juju show-operation`. Replace `22` with that ID:

```text
juju show-task 22
```

To {ref}`follow progress messages <watching-task-progress>` for a pending or running task, add `--watch`. Leave it off to check once.

```{ibnote}
See more: {ref}`command-juju-show-task`
```

(cancel-a-task)=
### Cancel a task

```{ibnote}
See also: {ref}`cancelling-tasks`
```

To request cancellation, pass the exact task ID returned by `juju run` or `juju show-operation`. Replace `22` with that ID:

```text
juju cancel-task 22
```

{ref}`Inspect the task by ID <show-details-about-a-task>` to check whether it stopped.

```{ibnote}
See more: {ref}`command-juju-cancel-task`
```

(manage-action-operations)=
## Manage action operations

```{ibnote}
See also: {ref}`operation`
```

(view-the-pending-running-or-completed-operations)=
(list-operations)=
### List operations

```{ibnote}
See also: {ref}`listing-operations`
```

To find recorded operations in the current model:

```text
juju operations
```

The list includes operations from `juju run` and `juju exec`. To find operations with a completed task, add `--status completed`. Check the operation ID in the results; the operation itself may still be running.

```{ibnote}
See more: {ref}`command-juju-operations`
```

(show-details-about-an-operation)=
### Show details about an operation

```{ibnote}
See also: {ref}`inspecting-operations`
```

To check the state of a request and find its task IDs, pass the operation ID from `juju run` or `juju operations`. Replace `21` with that ID:

```text
juju show-operation 21
```

To retrieve output for an individual target, use its task ID to {ref}`read the task's result <show-details-about-a-task>`.

```{ibnote}
See more: {ref}`command-juju-show-operation`
```

(debug-an-action)=
## Debug an action

```{ibnote}
See also: {ref}`debugging-actions`
```

To attach a debug session for an action defined by the charm, give `debug-hooks` the unit name and the action name. This attaches the session; it does not queue the action. For unit `git/0` and its `add-repo` action:

```text
juju debug-hooks git/0 add-repo
```

Keep the session open and {ref}`queue the action <run-an-action>` on the same unit from a separate terminal. In the debug window, run the handler with the command shown in the session. Exit that window when you finish to let Juju continue processing events for the unit.

```{ibnote}
See more: {ref}`command-juju-debug-code`, {ref}`command-juju-debug-hooks`
```
