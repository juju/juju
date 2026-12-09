---
myst:
  html_meta:
    description: "How charms define Juju actions, how operators find and queue them, and how units validate parameters and report results."
---

(action)=
# Action

```{ibnote}
See also: {ref}`Juju CLI | Manage actions <manage-actions>`, {ref}`Terraform Provider for Juju | Manage actions <tfjuju:manage-actions>`
```

```{ggarch}
:file: ../juju.ggarch
:view: e25-action
:caption: A deployed application's charm supplies its action definitions. Here the charm defines a backup action, and a user discovers it by looking up the application.
:alt: An application uses a charm, and that charm defines the highlighted action named backup.
```

In Juju, an action is a named piece of work that a {ref}`charm <charm>` defines for its {ref}`application <application>`, such as backing up a database. You {ref}`find an action <finding-action-definitions>` by its deployed application, then {ref}`ask Juju to queue it <queuing-actions>` for selected {ref}`units <unit>`. When Juju records the request, its {ref}`operation <operation>` tracks the {ref}`tasks <task>` created for the targets.

(defining-actions)=
## Defining actions

A charm declares its actions in `actions.yaml`. An action name can contain only lowercase ASCII letters, digits and hyphens, and must start and end with a letter or digit. The name `juju` and names beginning with `juju-` are reserved, except for charms whose own name begins with `juju-`.

An action's `description` is what callers see when they look up the definition. If omitted, callers see `No description`. `params` maps parameter names to [JSON Schema](https://json-schema.org/) property definitions; `required` lists the names the caller must supply. Juju rejects invalid definitions when it reads the charm, including `$ref` and `$schema` keys inside `params`.

The action schema sets `additionalProperties` to `false` unless the definition overrides it. To accept undeclared parameters, the definition can set `additionalProperties: true`.

Juju accepts `parallel` and `execution-group` in the definition, but does not use either field from the definition to schedule tasks.

(finding-action-definitions)=
## Finding action definitions

```{ibnote}
See also: {ref}`Juju CLI | List all actions <list-all-actions>`, {ref}`Juju CLI | Show details about an action <show-details-about-an-action>`
```

Looking up an application's actions returns the names, descriptions and parameter schemas defined by the charm that the application currently uses. An application with no actions returns an empty collection; an unknown application fails the lookup.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(queuing-actions)=
## Queuing actions

```{ibnote}
See also: {ref}`Juju CLI | Run an action <run-an-action>`, [Terraform Provider for Juju | Run an action](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-actions/#run-an-action)
```

```{ggarch}
:file: ../juju.ggarch
:view: e25-action-enqueue
:caption: Queuing and validating an action happen at different boundaries. In this example the controller accepts the action name and records the task. The unit agent checks the parameters when it prepares to run the task.
:alt: The client requests an action. The controller checks the name against the application's charm and queues a task. The unit agent fetches the queued task and validates its parameters against the installed charm.
```

Queuing an action requests work on selected units of one application. A recorded operation stores one action name and one set of supplied parameter values for all its targets. Supplying different values to different units requires separate operations. The controller refuses the request if the application's current charm does not define the action.

A user can name a unit directly or ask Juju to select the application's leader. Juju resolves leadership before it creates the task; the leader can change before execution. If Juju cannot resolve the leader, it reports a failure for that target. If no target can be resolved, Juju rejects the request without creating an operation.

The controller does not apply the model's change block to action requests. It applies the block when {ref}`queuing shell commands <queuing-shell-commands>`.

The controller returns the {ref}`operation ID <operation>` if it creates the operation, and a {ref}`task ID <task>` for each task it creates. If a target fails, other targets can still have tasks. A task ID confirms that Juju queued the task; it does not confirm that the unit accepted its parameters or ran the action. Use these IDs to {ref}`track the run <tracking-action-runs>`.

**Who can do this:** A user with at least {ref}`model write access <model-write-access>`.

(action-execution)=
## Action execution

Before running an action, the unit agent validates the supplied parameters against the action schema in its installed charm. Only after validation does it insert declared defaults for omitted values, so a default does not satisfy `required`. If validation fails, the task reports `error` and the agent does not run the action. Juju does not preserve object or array parameter types through the queue: the unit receives them as strings, so a schema requiring an object or array rejects the value at this stage.

The unit agent normally runs the installed charm's executable `dispatch` script with `JUJU_DISPATCH_PATH` set to `actions/<action-name>`. Only if `dispatch` is missing does the agent look for an executable at that path in the charm. A non-executable `dispatch` is an error, not a reason to fall back. If neither handler exists, the normal launch path fails even if Juju queued the task.

Action code can read input with {ref}`action-get <hook-command-action-get>`, report progress with {ref}`action-log <hook-command-action-log>`, record result values with {ref}`action-set <hook-command-action-set>`, and mark the task failed with a message using {ref}`action-fail <hook-command-action-fail>`. Marking a task failed does not stop the handler. To diagnose a task that was queued but did not run, or to retrieve results, {ref}`inspect the task <inspecting-tasks>`.

The execution environment includes the {ref}`generic hook environment variables <generic-environment-variables>` and these action-specific variables:

- `JUJU_ACTION_NAME`: The name of the action.
- `JUJU_ACTION_UUID`: The task ID. Despite the variable name, IDs for newly queued tasks are numeric.
- `JUJU_ACTION_TAG`: The full task tag.

(debugging-actions)=
### Debugging actions

```{ibnote}
See also: {ref}`Juju CLI | Debug an action <debug-an-action>`
```

An active debug session on the target unit intercepts a matching action when it reaches handler execution. Attaching a session neither queues the action nor bypasses parameter validation. In a manual debug session, the handler does not run until the user starts it.

(tracking-action-runs)=
## Tracking action runs

An action request can send work to several units, and each unit can finish at a different time. When Juju queues the work, it gives the overall request an {ref}`operation ID <inspecting-operations>` and each task its own {ref}`task ID <inspecting-tasks>`. The operation shows the overall state. Use the task ID to {ref}`follow progress <watching-task-progress>` and retrieve output for one target.

To find a recorded request without its ID, {ref}`list operations by action name <listing-operations>`. Save any output you need before the {ref}`operation and task records are removed <retaining-operation-and-task-results>`.
