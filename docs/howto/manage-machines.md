---
myst:
  html_meta:
    description: "Add, inspect, recover, and remove Juju machines. Connect to machines by SSH and copy files."
---

(manage-machines)=
# How to manage machines

```{ibnote}
See also: {ref}`machine`
```

This document shows how to manage machines.

(add-a-machine)=
## Add a machine

```{ibnote}
See also: {ref}`Adding a machine <adding-a-machine>`
```

To request a new machine in the current model, run:

```text
juju add-machine
```

Use command options to request multiple machines, select a base, or set machine constraints. To add an LXD container, supply `lxd` for a new host or `lxd:<machine-id>` for an existing top-level host.

The command reports the new machine ID. {ref}`Check its status <view-the-status-of-a-machine>` to follow provisioning before you use it.

```{ibnote}
See more: {ref}`command-juju-add-machine`
```

````{note}
Issues during machine provisioning can occur at any stage in the following sequence: Provision resources/a machine M from the relevant cloud, via cloud-init maybe network config, download the `jujuagentd` binaries from the controller, start `jujuagentd`.

If provisioning stalls, check whether the instance ID is still `pending` or the instance is already running. A running instance with an agent that has not started needs different troubleshooting from a failed allocation.

```{ibnote}
See more: {ref}`troubleshoot-your-deployment`
```

````

(add-an-existing-machine)=
## Add an existing machine

```{ibnote}
See also: {ref}`Registering an existing host <registering-an-existing-host>`
```

To add a host you already manage, make sure your client can reach it by SSH and the host can reach the controller. Pass the SSH login as `ssh:<user>@<host>`:

```text
juju add-machine ssh:ubuntu@192.0.2.10
```

Juju detects the host's base and installs the machine agent. To select keys for the SSH setup, use the `--private-key` and `--public-key` options as needed.

```{ibnote}
See more: {ref}`command-juju-add-machine`
```

(retry-provisioning-for-a-failed-machine)=
## Retry provisioning for a failed machine

```{ibnote}
See also: {ref}`Retrying machine provisioning <retrying-machine-provisioning>`
```

After addressing the reported provisioning error for an unprovisioned top-level machine, request a retry by its machine ID. For example, to retry machine `3`:

```text
juju retry-provisioning 3
```

Check `juju show-machine 3` for provisioning progress and a backing instance ID. If the instance ID was already assigned and you have lost that instance, use {ref}`reprovisioning <reprovision-a-machine>` instead.

If the failed machine is an LXD container, {ref}`inspect its host's entry <view-details-about-a-machine>` to read the child's status and {ref}`investigate the provisioning error <troubleshoot-your-deployment>`.

```{ibnote}
See more: {ref}`command-juju-retry-provisioning`, {ref}`command-juju-show-machine`
```

(list-all-machines)=
## List all machines

```{ibnote}
See also: {ref}`Viewing machines <viewing-machines>`
```

To see a list of all the available machines, use the `machines` command:

```text
juju machines
```

The output should be similar to the one below:

```text
Machine  State    Address         Inst id        Base          AZ  Message
0        started  10.136.136.175  juju-552e37-0  ubuntu@22.04      Running
1        started  10.136.136.62   juju-552e37-1  ubuntu@22.04      Running
```

Read `Machine` for the Juju machine ID. Container IDs include their host's ID. `Inst id` can show the provider's display name; {ref}`view the machine details <view-details-about-a-machine>` for its exact `instance-id`.

```{ibnote}
See more: {ref}`command-juju-machines`
```

(view-details-about-a-machine)=
## View details about a machine

```{ibnote}
See also: {ref}`Viewing machines <viewing-machines>`
```

To inspect machine `0`, including any LXD containers it hosts, run:

```text
juju show-machine 0
```

In the YAML output, check `juju-status` for the machine agent and `machine-status` for the backing instance. Details for LXD children appear in the host's `containers` mapping. For example, pass `0` to inspect `0/lxd/5`; passing `0/lxd/5` alone selects no top-level entry.

````{dropdown} Example output

```text
model: localhost-model
machines:
  "0":
    juju-status:
      current: started
      since: 27 Oct 2022 09:37:17+02:00
      version: 4.0.15
    hostname: juju-552e37-0
    dns-name: 10.136.136.175
    ip-addresses:
    - 10.136.136.175
    instance-id: juju-552e37-0
    machine-status:
      current: running
      message: Running
      since: 27 Oct 2022 09:36:10+02:00
    base:
      name: ubuntu
      channel: "22.04"
    network-interfaces:
      eth0:
        ip-addresses:
        - 10.136.136.175
        mac-address: 00:16:3e:cc:f2:16
        gateway: 10.136.136.1
        space: alpha
        is-up: true
    constraints: arch=amd64
    hardware: arch=amd64 cores=0 mem=0M
```

````

```{ibnote}
See more: {ref}`command-juju-show-machine`
```

(view-the-status-of-a-machine)=
## View the status of a machine

```{ibnote}
See also: {ref}`Viewing machines <viewing-machines>`
```

To check a machine's status alongside the units assigned to it, run:

```text
juju status
```

Find the machine ID on its row in the `Machine` section. `State` shows the machine agent's status; `Message` can show the provider's provisioning progress or error. Cross-check the units in the `Unit` section before deciding which component to investigate.

````{dropdown} Example output

```text
Model            Controller            Cloud/Region         Version  SLA          Timestamp
localhost-model  localhost-controller  localhost/localhost  4.0.15   unsupported  13:51:33+02:00

App       Version  Status   Scale  Charm     Channel  Rev  Exposed  Message
influxdb           waiting    0/1  influxdb  stable    24  no       waiting for machine

Unit        Workload  Agent       Machine  Public address  Ports  Message
influxdb/0  waiting   allocating  2                               waiting for machine

Machine  State    Address  Inst id  Base          AZ  Message
2        pending           pending  ubuntu@20.04      Retrieving image: rootfs: 4% (10.87MB/s)

```

````

```{ibnote}
See more: {ref}`command-juju-status`
```

## Manage constraints for a machine

```{ibnote}
See also: {ref}`constraint`
```

**Set values.** To override specific model constraint values when requesting a new machine, pass those keys and values to `--constraints`. The model's values for other keys still apply:

```text
juju add-machine --constraints="cores=4 mem=16G"
```

Use the returned machine ID with `juju show-machine` to check the effective constraints.

````{dropdown} Example outcome

```text
$ juju add-machine --constraints="cores=4 mem=16G"
created machine 0
$ juju show-machine 0
model: test
machines:
  "0":
    juju-status:
      current: pending
      since: 20 Mar 2023 12:58:52+01:00
    instance-id: pending
    machine-status:
      current: pending
      since: 20 Mar 2023 12:58:52+01:00
    base:
      name: ubuntu
      channel: "22.04"
    constraints: cores=4 mem=16384M
```

````

```{ibnote}
See more: {ref}`command-juju-add-machine`, {ref}`add-a-machine`
```

**Get values.** To view the constraints recorded for machine `0`, run:

```text
juju show-machine 0
```

Read the `constraints` field for that machine.

````{dropdown} Example output

```text
model: controller
machines:
  "0":
    juju-status:
      current: started
      since: 01 Mar 2023 15:08:34+01:00
      version: 4.0.15
    hostname: juju-6a1e1b-0
    dns-name: 10.136.136.239
    ip-addresses:
    - 10.136.136.239
    instance-id: juju-6a1e1b-0
    machine-status:
      current: running
      message: Running
      since: 07 Feb 2023 13:53:20+01:00
    base:
      name: ubuntu
      channel: "22.04"
    network-interfaces:
      enp5s0:
        ip-addresses:
        - 10.136.136.239
        mac-address: 00:16:3e:4d:aa:69
        gateway: 10.136.136.1
        space: alpha
        is-up: true
    constraints: virt-type=virtual-machine
    hardware: arch=amd64 cores=0 mem=0M virt-type=virtual-machine
    controller-member-status: has-vote
```

````

```{ibnote}
See more: {ref}`command-juju-show-machine`
```

(reprovision-a-machine)=
## Reprovision a machine

```{ibnote}
See also: {ref}`Reprovisioning a machine <reprovisioning-a-machine>`
```

Use reprovisioning after confirming with the cloud provider that the old instance is lost. Check that the machine is eligible and note its current instance ID. If the instance is still usable, restore its connectivity or agent rather than replacing it.

```{warning}
Reprovisioning replaces the machine's units and does not recover the old instance's local data. Check {ref}`storage backing <storage-backing>` and make sure you have a backup outside the lost machine for any data you need to restore.
```

1. Request replacement of the lost instance for machine `3`:

   ```text
   juju reprovision-machine 3
   ```

   ```{ibnote}
   See more: {ref}`command-juju-reprovision-machine`
   ```

2. Check for a new instance ID and a started machine agent:

   ```text
   juju show-machine 3
   ```

   ```{ibnote}
   See more: {ref}`command-juju-show-machine`
   ```

3. Check that the replacement units are assigned to machine `3` and their workloads have reached the expected status:

   ```text
   juju status
   ```

   ```{ibnote}
   See more: {ref}`command-juju-status`
   ```

## Execute a command inside a machine

To run a command in a machine, use the `exec` command followed by the target machine(s) (`--all`, `--machine`, `--application` or `--unit`) and the commands you want to run. For example:

```text

# Run the 'echo' command in the machine corresponding to unit 0 of the 'ubuntu' application:
juju exec --unit ubuntu/0 echo "hi"

# Run the 'echo' command in all the machines corresponding to the 'ubuntu' application:
 juju exec --application ubuntu echo "hi"

```

The `exec` command can take many other flags, allowing you to specify an output file, run the commands sequentially (the default is to run them in parallel), etc.

```{ibnote}
See more: {ref}`command-juju-exec`
```

(access-a-machine-via-ssh)=
## Access a machine via SSH

```{ibnote}
See also: {ref}`ssh-server-access`
```

Before connecting, check your {ref}`access to the destination model <ssh-server-access>` and {ref}`add your public key <add-an-ssh-key>` if needed. You can connect using the Juju CLI or OpenSSH.

(access-a-machine-with-the-juju-cli)=
### Use the `juju ssh` command

To open a shell or run a command on a machine, use the machine ID or the name of a unit it hosts from `juju status`. For example, to run `echo hello` on machine 0:

```text
juju ssh 0 echo hello
```

```{ibnote}
See more: {ref}`command-juju-ssh`
```

(verify-ssh-host-fingerprints)=
### Use the OpenSSH `ssh` command

Before starting OpenSSH, display the two expected {ref}`host key fingerprints <ssh-server-host-keys>` for the target, for example machine 0:

```text
juju ssh --print-keys 0
```

Then print the OpenSSH command for the same target. To use a specific private key, pass `--ssh-key <path>` so the printed command includes it:

```text
juju ssh --show-command 0
```

Run the printed command. If OpenSSH asks you to trust a key, compare the first hop with the **controller SSH jump server** fingerprint and the inner hop with the **target virtual host** fingerprint. Accept only a match for that hop.

```{ibnote}
See more: [OpenSSH](https://www.openssh.com/)
```

(recover-access-to-a-machine)=
### Recover access to a machine

If the machine agent cannot start, use access provided by the cloud, such as `lxc shell` for an LXD instance. To prepare a direct SSH recovery route in advance, provision machines with a separate administrator public key using {ref}`model-config-cloudinit-userdata`. Direct SSH also requires a network route to the machine.

(copy-files-between-machines)=
## Copy files securely between machines

```{ibnote}
See also: {ref}`ssh-server-file-transfer`
```

Use `juju scp` with a machine ID or the name of a machine-backed unit. For a copy between two remote machines, pass `-3` to OpenSSH `scp` to transfer the data through your client. For example:

```text
juju scp -- -3 0:/var/tmp/report.txt 1:/var/tmp/report.txt
```

```{caution}
Options specific to `scp` must be preceded by double dashes: `--`.
```

````{dropdown} Examples:

Copy 2 files from two MySQL units to the local backup/ directory, passing `-v` to scp as an extra argument:

```text
juju scp -- -v mysql/0:/path/file1 mysql/1:/path/file2 backup/
```

Recursively copy the directory `/var/log/mongodb/` on the first MongoDB server to the local directory remote-logs:

```text
juju scp -- -r mongodb/0:/var/log/mongodb/ remote-logs/
```

Copy a local file to the second apache2 unit in the model "testing". Note that the `-m` here is a Juju argument so the characters `--` are not used:

```text
juju scp -m testing foo.txt apache2/1:
```

````

```{ibnote}
See more: {ref}`command-juju-scp`
```

(remove-a-machine)=
## Remove a machine

```{ibnote}
See also: {ref}`Removing a machine <removing-a-machine>`
```

Before retiring a machine, {ref}`check the model's volume and filesystem inventory <identify-storage-backing>` for data you need to keep. Include unattached backing in the search. Verify a backup outside the machine if its data could be lost. The removal preview reports affected units' storage, not all machine-owned storage; an empty preview does not establish that the data will survive.

To remove machine `3`, first check what would be affected:

```text
juju remove-machine --dry-run 3
```

If you need to keep a cloud instance that still hosts a unit, stop before removing its last unit. That can {ref}`schedule removal of the machine <removing-the-last-units-on-a-machine>` and its backing. Do not rely on a later `--keep-instance` request to prevent that cleanup.

If you do not need to keep the instance, remove any units or child containers listed in the preview. If machine `3` still appears in model status once those dependencies are gone, request removal without retention:

```text
juju remove-machine 3
```

If machine `3` already has no units or child containers and removal has not started, request removal from Juju with instance retention:

```text
juju remove-machine --keep-instance 3
```

Verify that the instance remains in the cloud. Use forced removal only as a last resort; verify any required provider cleanup separately from the machine's disappearance from model status.

```{ibnote}
See more: {ref}`command-juju-remove-machine`
```
