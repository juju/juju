---
myst:
  html_meta:
    description: "Juju status reference: application and unit status values, workload status, agent status, and status transition diagrams."
---

(status)=
# Status

In Juju, status is reported information about how an entity is operating. A unit has separate workload and agent statuses; an application's display can use its units' workload statuses.

## Types of status

(application-display-status)=
(application-status)=
### Application status

An explicit application status takes precedence. Otherwise, Juju displays the most severe {ref}`unit workload status <unit-workload-and-agent-status>` in this order: error, blocked, maintenance, waiting, active, terminated, unknown. Among units with equal severity, the leader's status takes precedence, then that of the lowest-numbered unit. An application with no units and no explicit status displays unknown.

The following figure provides an illustration of the status an application may be in at a given time, and lists the reasons for the transitions between different statuses:

![application_status](status.png)

(reporting-application-status)=
#### Reporting application status

The charm on the leader unit can report status for the application instead of {ref}`its own workload <reporting-unit-workload-status>`. Reporting application status does not change any unit's workload status.

(unit-status)=
### Unit status

The unit status is given by the status of its workload/charm and the status of its Juju agent.

```{note}
A unit's status is usually expressed as `<workload status>/<agent status>`, e.g. , `active/idle` or `unknown/lost`.
```

(workload--charm-status)=
#### Workload / charm status

The workload / charm status reports the status of the charm(ed service):

```{caution}

Except for `error`, `terminated` and `unknown`, which are set by Juju, the workload status is generally speaking set by the charm.  As such, its semantics is ultimately up to the charm author. The meanings listed below represent just the ideal case, if the charm author has followed the best practice guidelines.

```

| Status | Meaning |
|--|--|
| `error`| The unit is in error, likely from a hook failure. |
| `blocked` | The charm is stuck. Human intervention is required. |
| `maintenance` | The charm is performing some (long-running) task such as installing a package or restarting a service. No human intervention is required.|
| `waiting` | The workload is waiting, for example for a related application or for initial machine allocation. Read the message for context. |
| `active` | The charm is alive and well. Everything's fine. |
| `unknown` | The charm status is unknown. It may be still setting up, or something might have gone wrong. |
| `terminated` | The workload is being destroyed, e.g. as a consequence of `juju destroy-model`. |

#### Agent status

The agent status reports the status of the Juju agent running in the unit as it interacts with the `juju` controller:

| Status | Meaning|
|--|--|
|`allocating` | Juju is allocating the unit agent. |
| `idle` | The agent is idle. |
| `executing` | The agent is executing a task. |
| `error` | The agent recorded an error; full status projects it onto the workload row. |
| `lost` | The Juju agent is unresponsive, or its pod/container has unexpectedly come down. |

The agent status is determined and set by the Juju agent, so it cannot be directly controlled by the charm or a human operator.

The {ref}`initial unit status <initial-unit-status>` separates allocation from workload readiness. Later, {ref}`agent errors, presence and pod state <unit-workload-and-agent-status>` can change the displayed pair.

## Status in the output of `juju status`

In the output of `juju status`, application status is given under `Application > Status` and unit status -- consisting, as we said, of the workload / charm status and of the Juju agent status -- is given under `Unit > Workload, Agent`.

````{dropdown} Expand to view a sample 'juju status' output

```text
Model        Controller           Cloud/Region        Version  SLA          Timestamp
charm-model  tutorial-controller  microk8s/localhost  4.0.15   unsupported  14:23:55+02:00

App             Version  Status  Scale  Charm           Channel    Rev  Address         Exposed  Message
demo-api-charm  1.0.0    active      1  demo-api-charm               0  10.152.183.175  no
postgresql-k8s  14.7     active      1  postgresql-k8s  14/stable   73  10.152.183.237  no       Primary

Unit               Workload  Agent  Address      Ports  Message
demo-api-charm/0*  active    idle   10.1.157.72
postgresql-k8s/0*  active    idle   10.1.157.74         Primary
```

````

```{ibnote}
See more: {ref}`command-juju-status`
```
