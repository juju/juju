---
myst:
  html_meta:
    description: "The Juju controller's SSH server: connections, access, host keys, machine and Kubernetes destinations, and availability."
---

(juju-ssh-proxy)=
(juju-ssh)=
(ssh-server)=
# SSH server

```{ibnote}
See also: {ref}`Juju CLI | Access a machine via SSH <access-a-machine-with-the-juju-cli>`, {ref}`OpenSSH | Access a machine via SSH <verify-ssh-host-fingerprints>`
```

```{versionadded} 4.1.0
```

```{ggarch}
:file: ../juju.ggarch
:view: Native jump connection
:caption: Both SSH connections end on the same controller node. The jump server accepts the client's first connection. Through it the client opens a second connection to the virtual host on that node. The command runs on the chosen machine or in the chosen container.
:alt: Inside the controller's SSH server, the jump server presents the controller host key and forwards the client's inner SSH stream to the virtual host, which presents the target host key. Only one tunnel crosses from the client to the controller.
```

In Juju, the **SSH server** is the part of the {ref}`controller <controller>` that lets a client reach a {ref}`machine <machine>` or {ref}`unit <unit>` without a network route from the client to the workload. By default, when you run {ref}`juju ssh <command-juju-ssh>`, your client {ref}`connects to this server first <ssh-server-connections>`. To connect this way, you need a {ref}`public key registered for your Juju user in the destination model <ssh-key-authorization>` and {ref}`either admin access to that model or superuser access to the controller <ssh-server-access>`. The {ref}`target <ssh-server-targets>` determines where the command runs and whether the session supports SFTP or local port forwarding.

(ssh-proxy-architecture)=
(juju-ssh-proxy-architecture)=
(ssh-server-connections)=
## SSH server connections

```{ibnote}
See also: {ref}`Juju CLI | Use SSH and file copy when upgrading from 3.6 to 4.1 <juju-ssh-and-juju-scp-go-through-the-controller-by-default>`
```

By default, {ref}`juju ssh <command-juju-ssh>` and {ref}`juju scp <command-juju-scp>` connect first to the controller's **jump server** (authenticating as a Juju user) and, through that tunnel, open a second SSH connection to the **virtual host** for the chosen target on the controller. Neither connection opens a shell on the controller itself.

External API clients (such as JAAS) can instead relay SSH through the controller API using an API token with {ref}`admin access to the destination model <user-access-model-admin>`, bypassing jump-server SSH key login.

(availability-and-limitations)=
(juju-ssh-proxy-availability)=
(ssh-server-availability)=
(ssh-server-listener)=
## SSH server listener

To connect to the jump server, a client must reach a controller node on its SSH port (TCP 17022 by default, set at bootstrap with {ref}`ssh-server-port <controller-config-ssh-server-port>` or updated by the controller charm).

Reaching the listener does not establish that a session can start. A machine target also requires the machine agent to open a {ref}`reverse tunnel <ssh-server-machine-sessions>` back to the controller; a Kubernetes target requires the {ref}`Kubernetes API and a running container <ssh-server-kubernetes-sessions>`. If the machine agent cannot run, use {ref}`agent-independent recovery <recover-access-to-a-machine>`.

Changing the SSH port or {ref}`ssh-max-concurrent-connections <controller-config-ssh-max-concurrent-connections>` restarts the listener. When the jump listener on a node reaches `ssh-max-concurrent-connections`, it refuses new connections until an existing one closes.

(kubernetes-vs-machine-targets)=
(juju-ssh-kubernetes-vs-machines)=
(ssh-server-destinations)=
(ssh-server-targets)=
## SSH server targets

The server accepts a top-level machine or machine-backed unit on machine models, and a container in a unit on Kubernetes models. It refuses nested machine IDs (connect to the parent machine instead) and machine numbers in a Kubernetes model (use a unit target instead). With {ref}`juju ssh <command-juju-ssh>`, pass a unit name; the CLI selects the `charm` container unless you specify another with `--container`.

| Target | Where a shell or command runs | SFTP | Local TCP forwarding |
|---|---|---|---|
| Top-level machine, or a unit assigned to a machine | On the {ref}`machine <ssh-server-machine-sessions>` | {ref}`Supported <ssh-server-file-transfer>` | {ref}`Supported <ssh-server-port-forwarding>` |
| Container in a unit in a Kubernetes model | In that {ref}`container in the unit's pod <ssh-server-kubernetes-sessions>` | {ref}`Not supported <ssh-server-file-transfer>` | {ref}`Not supported <ssh-server-port-forwarding>` |

OpenSSH clients connecting directly to the jump server address targets by a `juju.local` virtual hostname (printed by `juju ssh --show-command`).

(ssh-server-host-keys)=
## SSH server host keys

A jump-server session involves two host keys:

- **Controller host key:** presented by the jump server and shared across that controller's nodes. After a model moves to another controller, verify this hop against the destination controller.
- **Virtual host key:** presented by the virtual host for the target. A machine and its units share one virtual key, distinct from the machine's own SSH daemon key; on Kubernetes, containers in the same unit share one virtual key.

By default, {ref}`juju ssh <command-juju-ssh>` verifies both keys against the controller API. When using OpenSSH directly, {ref}`compare each fingerprint <verify-ssh-host-fingerprints>` with `juju ssh --print-keys <target>` before trusting the endpoint.

(authentication-and-authorization)=
(juju-ssh-proxy-authentication)=
(ssh-server-access)=
## SSH server access

```{ibnote}
See also: {ref}`Juju CLI | Use an SSH key <use-an-ssh-key>`, {ref}`Juju CLI | Add an SSH key <add-an-ssh-key>`, [Terraform Provider for Juju | Add an SSH key](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-ssh-keys/#add-an-ssh-key)
```

The jump server authenticates your Juju user with an SSH public key and verifies that the **same key** is registered for that user in the destination model. On this route the user's key authenticates to Juju, not to the machine's SSH daemon.

**Who can do this:** A {ref}`destination-model admin <user-access-model-admin>` or {ref}`controller superuser <user-access-controller-superuser>` using an {ref}`SSH key authorized for that user in the destination model <ssh-key-authorization>`. Model `write` alone is insufficient. Controller `superuser` does not waive the key requirement.

(machines)=
(ssh-server-machine-destinations)=
(ssh-server-machine-sessions)=
## SSH server machine sessions

```{ibnote}
See also: {ref}`Juju CLI | Access a machine via SSH <access-a-machine-with-the-juju-cli>`, {ref}`OpenSSH | Access a machine via SSH <verify-ssh-host-fingerprints>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Machine SSH reverse tunnel
:caption: The machine agent opens a tunnel back to the controller node that requested it, then connects the tunnel to the SSH daemon on its own machine. The controller uses the returned stream for SSH; it does not dial the machine from outside.
:alt: In order, the controller requests a tunnel, the machine agent connects back to that controller and connects to its local SSH daemon, and the controller logs in to the daemon over the tunnel. The agent and daemon are on the same machine.
```

For a machine or machine-backed unit, the controller asks the machine agent to open a reverse tunnel back to that controller node and logs in to the machine's SSH daemon as `ubuntu`, regardless of the user's Juju account. A missing, dead or unassigned unit cannot start a machine session.

The machine agent must be running and able to reach the controller node, and the machine's SSH daemon must have host keys the agent can report. If the agent cannot start, use a {ref}`recovery route independent of the agent <recover-access-to-a-machine>`.

(kubernetes)=
(ssh-server-kubernetes-destinations)=
(ssh-server-kubernetes-sessions)=
## SSH server Kubernetes sessions

```{ibnote}
See also: {ref}`Juju CLI | Open a shell in a workload container <debug-a-k8s-charm-with-a-workload>`
```

For a Kubernetes unit, the controller asks the Kubernetes API to run the command in the selected container. The unit must exist and have a running pod; the container must be running and provide `sh` (no SSH daemon is needed).

If the client sends no command, the server requests `/bin/sh` (see {ref}`juju ssh <command-juju-ssh>` for the Juju CLI default). When a command exits, the server returns its exit status.

(ssh-server-file-transfer)=
## SSH server file transfer

```{ibnote}
See also: {ref}`Juju CLI | Copy files securely between machines <copy-files-between-machines>`
```

For a machine or a machine-backed unit, the SSH server forwards SFTP requests to the SFTP subsystem on the machine. It does not support SFTP for Kubernetes targets; use {ref}`juju scp <command-juju-scp>` to copy between your computer and a container instead.

(ssh-server-port-forwarding)=
## SSH server port forwarding

For a machine or a machine-backed unit, local TCP forwarding carries a connection from the client through the session. The **machine** opens the connection to the requested host and port, so the destination must be reachable from that machine. The controller's SSH server does not support local forwarding for Kubernetes targets; choosing another container does not enable it.
