---
myst:
  html_meta:
    description: "Understand Juju agents: controller, machine, unit, and model agents that manage deployments through jujuagentd and containeragent processes."
---

(agent)=
# Agent

In Juju, an agent is a group of workers that manages a {ref}`controller <controller>`, {ref}`model <model>`, {ref}`machine <machine>` or {ref}`unit <unit>`. Workers run in a {ref}`jujuagentd` or {ref}`containeragent` process. On machines, the {ref}`unit workers run inside the machine agent process <unit-agents-on-machines>`.

On machines, `systemd` manages the machine agent process.

## Types of agents

(controller-agent)=
### Controller agent

On machine and Kubernetes clouds, a `jujuagentd` process running workers responsible for a {ref}`controller <controller>`. This includes, among others, the `apiserver` worker, which is responsible for running the Juju API server.

(machine-agent)=
### Machine agent

On machine clouds, a `jujuagentd` process running workers responsible for a {ref}`machine <machine>`.

(model-agent)=
### Model agent

On machine and Kubernetes clouds, a `jujuagentd` process running workers responsible for all the {ref}`models <model>` associated with a given controller.

(unit-agent)=
### Unit agent

A named set of {ref}`unit workers on a machine <unit-agents-on-machines>`, or an agent in the {ref}`charm container on Kubernetes <unit-containers-on-kubernetes>`, responsible for one unit.

When a Juju user uses the client (e.g., types a command in the CLI), this goes to the controller agent's `apiserver`, which passes it on to the database. The database runs a background process that checks if anything has changed and, if so, emits an event (think "I've seen something that's changed. Do you care about it?"). The event cascades through Juju. The unit agent becomes aware of it by always polling the controller agent as part of a reconciliation loop trying to reconcile the unit agent's local state to the remote state on the controller (i.e., the state in the controller's database).

