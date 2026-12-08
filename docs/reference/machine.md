---
myst:
  html_meta:
    description: "How Juju identifies machines, provisions their backing instances, reports status, and handles recovery and removal."
---

(machine)=
# Machine

```{ibnote}
See also: {ref}`Juju CLI | Manage machines <manage-machines>`, {ref}`Terraform Provider for Juju | Manage machines <tfjuju:manage-machines>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Machine and its backing
:caption: In the Juju model, this machine has ID 3. The cloud instance that backs it has its own ID and runs the machine agent and a unit.
:alt: Juju machine 3 points to its backing node, which hosts a machine agent and a unit.
```

In Juju, a machine is a {ref}`model <model>`'s compute resource for running {ref}`units <unit>` on a {ref}`machine cloud <machine-cloud>`. A machine can represent a cloud instance, an existing host you supply, or an LXD container on another machine. Juju can assign the {ref}`machine ID <machine-identity>` before a new instance exists.

(machine-designations)=
(machine-identity)=
## Machine identity

Juju assigns each top-level machine a numeric ID within its model, such as `0` or `3`. The ID identifies the machine in Juju. The backing instance, when present, has a separate instance ID. {ref}`Reprovisioning a machine <reprovisioning-a-machine>` keeps the machine ID while replacing the backing instance.

(machines-and-units)=
## Machines and units

A machine can host units from one or more {ref}`applications <application>`. Units can share an existing machine or run on separate machines through {ref}`application placement <placement-directive-machine>`.

(placing-a-unit-on-a-machine)=
## Placing a unit on a machine

```{ibnote}
See also: {ref}`Juju CLI | Add a unit <add-a-unit>`
```

Without a placement Juju creates a new machine. For an existing machine it checks the placement against the constraints. A container directive creates a child on the specified or newly provisioned parent; a provider directive selects where to provision a new machine. The {ref}`unit addition <adding-machine-units>` determines which directive belongs to each unit.

**Who can do this:** The controller, as part of an accepted machine-unit placement.

(machine-status-details)=
## Machine status details

```{ibnote}
See also: {ref}`Juju CLI | Investigate a waiting unit <investigate-a-waiting-unit>`
```

A machine's instance status describes provisioning; its machine-agent status describes the agent. Details can include separate messages and a provider instance ID. A nested machine has its own status and is listed under its parent. A unit's {ref}`initial waiting message <initial-unit-status>` does not identify which machine component is delayed.

(machine-retirement-after-unit-removal)=
## Machine retirement after unit removal

```{ibnote}
See also: {ref}`Juju CLI | Remove a unit <remove-a-unit>`
```

When {ref}`unit removal is scheduled <scheduling-unit-removal>`, Juju can mark the machine and its cloud instance dying and schedule machine removal. A remaining live unit or a child machine prevents that cascade. Marking the instance dying is not confirmation that the provider has removed it.

**Who can do this:** The controller.

(machines-and-system-containers)=
(machines-and-lxd-containers)=
## Machines and LXD containers

An LXD container on a Juju machine is a separate machine in the same model. Its ID includes its host's ID: `0/lxd/5` is container `5` on machine `0`. Model status groups the container under its host. Juju provisions the child on a top-level host; it does not provision containers nested inside other containers.

(machine-base)=
## Machine base

A machine's base identifies the operating system and its channel, such as `ubuntu@22.04` or `ubuntu@22.04/stable`. An add request without a base uses the model's {ref}`default-base <model-config-default-base>` setting or, if that is unset, Juju's preferred supported Ubuntu LTS base.

(machine-customisation)=
(adding-a-machine)=
## Adding a machine

```{ibnote}
See also: {ref}`Juju CLI | Add a machine <add-a-machine>`, {ref}`Juju CLI | Add an existing machine <add-an-existing-machine>`, [Terraform Provider for Juju | Add a machine](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-machines/#add-a-machine)
```

Adding a machine registers it in the model and returns its machine ID. For a new cloud instance, Juju checks the request with the provider before registering the machine, then provisions the instance in the background. A {ref}`machine-specific constraint <constraint>` overrides the model's value for the same key. Juju keeps model constraints for keys the request omits. The provider determines which constraints it can satisfy. For example, {ref}`MAAS can allocate an existing machine or compose a VM <maas-machine>`.

An LXD request can name an existing top-level host or ask Juju to create one. A named host must have recorded hardware information. If the requested architecture and the host's recorded architecture differ, Juju refuses the request. When Juju creates both host and child, it returns the child's machine ID.

(registering-an-existing-host)=
An existing host can join the model without asking the cloud to allocate another instance. The host supplies the base and hardware information, and the Juju machine agent must be installed on it. If the model blocks changes, Juju refuses an add request.

**Who can do this:** A user with at least {ref}`model write access <model-access-levels>`.

(viewing-machines)=
## Viewing machines

```{ibnote}
See also: {ref}`Juju CLI | List all machines <list-all-machines>`, {ref}`Juju CLI | View details about a machine <view-details-about-a-machine>`, {ref}`Juju CLI | View the status of a machine <view-the-status-of-a-machine>`, [Terraform Provider for Juju | Reference an externally managed machine](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-machines/#reference-an-externally-managed-machine)
```

Model status shows each machine's ID, base, available addresses, hardware and constraints, and any child containers. The instance ID shows `pending` until Juju records a backing instance.

Juju reports the machine agent and the backing instance separately. A running instance does not mean the agent has started. Check the agent's status and the instance's status or provisioning message to tell whether to investigate instance creation or agent startup.

**Who can do this:** A user with at least {ref}`model read access <model-read-access>` or a {ref}`controller superuser <controller-superuser-access>`.

(retrying-machine-provisioning)=
## Retrying machine provisioning

```{ibnote}
See also: {ref}`Juju CLI | Retry provisioning for a failed machine <retry-provisioning-for-a-failed-machine>`
```

Retrying provisioning asks Juju to make another attempt for a machine with a provisioning error and no backing instance. Juju records the request first and attempts provisioning in the background. Retry applies to a failed initial allocation, not to an instance that was assigned and has since been lost. The model's compute retry does not provide a supported retry of LXD provisioning on the container's host.

**Who can do this:** A user with at least {ref}`model write access <model-access-levels>`, provided the model allows changes.

(reprovisioning-a-machine)=
## Reprovisioning a machine

```{ibnote}
See also: {ref}`Juju CLI | Reprovision a machine <reprovision-a-machine>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Machine after reprovisioning
:caption: Reprovisioning keeps the Juju machine ID but replaces the lost cloud instance and its units. Here, cloud instance B backs machine 3 and hosts web/1, a replacement for web/0 in the same application.
:alt: Before the loss, machine 3 points to cloud instance A hosting unit web/0. After replacement, the same machine 3 points to cloud instance B hosting unit web/1.
```

Reprovisioning replaces a lost cloud instance while keeping the machine ID. Juju accepts the request for a machine that has a recorded provider instance and is not being removed. The machine cannot be a controller, a manually added host, an LXD container, or a host of child containers. Juju refuses a second request while replacement is in progress, and refuses while the machine agent is present or the provider reports the instance running. It also refuses during model migration or controller upgrade.

Juju refuses if the machine has attached {ref}`model-scoped storage <storage-backing>`, if its storage or attachments are being removed, or if Juju cannot reliably determine the backing or its scope. For eligible machine-scoped storage, Juju keeps the storage identity and attachment intent, but provisions fresh backing. The contents of the lost instance's local disks and charm-local state are not recovered.

When Juju accepts the request, it clears the old backing association and marks the machine pending. The affected applications get replacement units with new IDs on that machine. Acceptance is not a readiness signal: check for a new instance ID, a started agent, and the replacement workloads' status.

**Who can do this:** A user with at least {ref}`model write access <model-access-levels>`, provided the model allows changes.

(rebooting-a-machine)=
## Rebooting a machine

A charm can request a reboot of its unit's machine during a hook. It can wait until the hook succeeds or interrupt the hook so it starts again after the reboot. If a parent machine needs to reboot, Juju directs its child container to shut down. The {ref}`charm's reboot interface <hook-command-juju-reboot>` is not available during an action.

**Who can do this:** A charm running a hook on a machine unit.

(removing-the-last-units-on-a-machine)=
## Removing the last units on a machine

```{ibnote}
See also: {ref}`Juju CLI | Remove a unit <remove-a-unit>`
```

If removing a unit leaves its machine with no live units and no child machines, Juju schedules that machine for removal. This also applies if you added the machine before deploying the unit.

(removing-a-machine)=
## Removing a machine

```{ibnote}
See also: {ref}`Juju CLI | Remove a machine <remove-a-machine>`, [Terraform Provider for Juju | Remove a machine](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-machines/#remove-a-machine)
```

Removing a machine schedules its removal from the model. Ordinary removal refuses while the machine still hosts units or non-dead child containers. A removal preview can show affected units and containers, and which of their storage attachments Juju expects to detach or remove. It is not a complete inventory of machine-owned storage.

Forced removal also schedules the removal of hosted units and child containers. By default, Juju starts normal cleanup and gives it one minute before a forced job can bypass the wait for the instance to be marked dead. A request can set that grace period to zero. Neither setting guarantees a time at which removal will finish.

Juju schedules removal of storage provisioned by the machine. Removing the units through this operation also detaches their storage without requesting destruction of independently provisioned unit storage. Consult the {ref}`storage backing <storage-backing>` before assuming data will outlive the machine.

The provisioner requests cleanup of a known cloud instance before ordinary removal completes, unless the request tells Juju to keep the instance. The provider determines whether cleanup destroys an instance or releases it back to inventory. For example, MAAS deletes a VM Juju composed, while a pre-existing machine is released. An existing host added manually was not allocated by Juju and does not have a Juju provider allocation to release.

If a request to keep an instance is refused after Juju records that preference, another removal request does not clear it. A forced request can also proceed if Juju cannot record the preference. Check the cloud when its outcome matters: disappearance from model status after forced removal does not show that the provider cleaned up the instance.

**Who can do this:** A user with at least {ref}`model write access <model-access-levels>`, provided the model allows removal.
