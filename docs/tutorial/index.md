---
myst:
  html_meta:
    description: "Deploy and integrate MongoDB and Data Integrator with Juju on Canonical Kubernetes in a Multipass VM."
---

(tutorial)=
# Get started with Juju

Juju is a tool for provisioning cloud infrastructure and deploying and operating applications on that infrastructure using charms. Charms are software packages that contain code for how to operate an application. Juju and charms work together to provide a cloud- and application-agnostic operations solution for any major operation (provision, install, configure, integrate, scale, upgrade, ...) on any type of cloud (Kubernetes or machines).

In this tutorial you will get acquainted with Juju and charms by deploying a database and giving a client access to it on a Kubernetes cloud.

What you'll need:
- A workstation that has sufficient resources to launch a virtual machine with 4 CPUs, 8 GB RAM, and 50 GB disk space.
- Familiarity with a terminal.
- Before launching the VM, check that the [Juju snap's `4.1/stable` channel](https://snapcraft.io/juju) is available. You'll install Juju inside the VM.

What you'll do:
- Set up an isolated test environment with Multipass, then set up Juju on Canonical Kubernetes. Use Juju to deploy, configure, and integrate MongoDB and Data Integrator, then write and read a record.

## Set up an isolated test environment

When you're trying things out it's nice to work in an isolated test environment. Let's spin up an Ubuntu virtual machine (VM) with Multipass!

First, [install Multipass](https://documentation.ubuntu.com/multipass/en/latest/how-to-guides/install-multipass/). These steps use Multipass 1.17.

Run `multipass list` before launching the VM. If you already have an instance named `my-juju-vm`, choose a different name and use it throughout the tutorial.

Launch the VM from your workstation:

```{terminal}
:copy:
:user:
:host:
multipass launch 24.04 --cpus 4 --memory 8G --disk 50G --name my-juju-vm

Launched: my-juju-vm
```

Now open a shell in the VM:

```{terminal}
:copy:
:user:
:host:
multipass shell my-juju-vm

Welcome to Ubuntu 24.04 LTS (GNU/Linux ...)
...
```

If the launch fails and leaves behind an instance from this attempt, follow the [Multipass instructions to remove that instance](https://documentation.ubuntu.com/multipass/stable/how-to-guides/manage-instances/remove-an-instance/) before retrying.

Anything you type after the VM shell prompt (`ubuntu@my-juju-vm:~$`) will run on the VM.


At any point:
- To exit the shell, press {kbd}`Ctrl`+{kbd}`D` or type `exit`.
- To stop the VM after exiting the VM shell, run `multipass stop my-juju-vm`.
- To restart the VM and re-open a shell into it, type `multipass shell my-juju-vm`.


## Set up Juju

```{ggarch}
:file: ../juju.ggarch
:view: Tutorial setup
:caption: Juju consists of a client and a controller. The controller gets compute, networking, and storage from the cloud, and gets charms from the Charmhub store or a local source.
:alt: The Juju CLI sends requests to the controller. Canonical Kubernetes is above the controller and Charmhub is below it.
```

You use a client to tell Juju what you want to run. The controller gets resources from a cloud and uses charms from [Charmhub](https://charmhub.io/) or a local source to deploy and operate applications. First, we'll set up a controller on our Kubernetes cloud.


### Prepare your cloud

To Juju a cloud is anything that has an API where you can request compute, storage, and networking.

This includes traditional machine clouds (Amazon AWS, Google GCE, Microsoft Azure, but also MAAS, OpenStack, Oracle OCI, and LXD) as well as Kubernetes clusters (Amazon EKS, Google GKE, Microsoft AKS but also Canonical Kubernetes or MicroK8s).

In this tutorial, we use [Canonical Kubernetes](https://documentation.ubuntu.com/canonical-kubernetes/) as a single-node cloud. Inside the VM, install the `k8s` snap:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
sudo snap install k8s --classic --channel=1.35-classic/stable
```

Bootstrap the cluster with the default configuration:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
sudo k8s bootstrap --timeout 5m
```

Wait for the cluster to report `ready` before continuing:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
sudo k8s status --wait-ready --timeout 5m

cluster status:           ready
...
network:                  enabled
...
local-storage:            enabled at /var/snap/k8s/common/rawfile-storage
...
```

Congratulations, your cloud is ready!

### Prepare Charmhub

So long as you're connected to the internet, your Juju can automatically reach Charmhub -- nothing to be done.

### Set up the `juju` CLI client

In this tutorial, you'll use the `juju` CLI to bootstrap the controller and work with it. You can also [bootstrap a controller with the Terraform Provider for Juju](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-controllers/#bootstrap-a-controller), which calls the `juju` binary for you.

In your VM, install the `juju` CLI client:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
sudo snap install juju --channel=4.1/stable

```

Now give the client access to your cloud. Import the Kubernetes endpoint and credential from the cluster's kubeconfig. Use `--client` to store them locally, because you don't have a controller yet:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
sudo k8s kubectl config view --raw | juju add-k8s ck8s --client

k8s substrate added as cloud "ck8s".
You can now bootstrap to this cloud by running 'juju bootstrap ck8s'.
```

Check that `ck8s` is in the client cloud list:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju clouds --client

Only clouds with registered credentials are shown.
There are more clouds, use --all to see them.
You can bootstrap a new controller using one of these clouds...

Clouds available on the client:
Cloud      Regions  Default    Type  Credentials  Source    Description
ck8s       0                   k8s   1            local     A Kubernetes Cluster
localhost  1        localhost  lxd   0            built-in  LXD Container Hypervisor
```

Ensure also that the client has access to Charmhub. Search for MongoDB, then ask for more information about the Kubernetes charm:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju find mongodb
```

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju info mongodb-k8s
```

Our `juju` client is ready! Take a quick look at what it can do: `juju help commands`. (You can also pipe a query to zoom in on feature: `juju help commands | grep application`.)

### Set up a Juju controller

A Juju controller is your Juju control plane -- the entity that holds the Juju API server and Juju's database. Anything you do in Juju post-controller-setup goes through a Juju controller, and to work properly the controller needs access to a cloud and to Charmhub (or a local source of charms). Let's set it up!

In your VM, use your client and its access to Canonical Kubernetes to bootstrap a Juju controller:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju bootstrap ck8s my-first-juju-controller

Creating Juju controller "my-first-juju-controller" on ck8s
Bootstrap to generic Kubernetes cluster
Creating k8s resources for controller "controller-my-first-juju-controller"
Downloading images
Starting controller pod
Bootstrap agent now started
Contacting Juju controller at ... to verify accessibility...

Bootstrap complete, controller "my-first-juju-controller" is now available in namespace "controller-my-first-juju-controller"

Now you can run
	juju add-model <model-name>
to create a new model to deploy k8s workloads.
```

Juju starts the controller in a Kubernetes pod in your VM.

To operate applications, the controller needs access to a cloud and to Charmhub (or a local source for charms). Bootstrap gave the controller access to `ck8s`. The controller also needs network access to Charmhub to deploy the charms in this tutorial.

At this point we could connect to it further clouds or set up the Juju dashboard. For the purpose of this tutorial, however, we will skip ahead to talking about users and permissions.

## Handle authentication and authorization

```{ggarch}
:file: ../juju.ggarch
:view: Tutorial authentication
:caption: A Juju user is someone who can log in to a controller through a client.
:alt: A user appears to the left of the Juju CLI. The controller, cloud, and Charmhub stay in the same positions.
```

Your client and controller can already talk to a cloud and Charmhub, but they don't run on their own -- enter the user! In Juju, the user is any person that can log in to a controller, and what they can do can be controlled at the level of the controller or some of the smaller entities associated with that controller. As the entity that has bootstrapped the controller, you have automatically been logged in and given `superuser` access. Let's verify:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju whoami

Controller:  my-first-juju-controller
Model:       <no-current-model>
User:        admin
```

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju show-user admin

user-name: admin
display-name: admin
access: superuser
date-created: 4 seconds ago
last-connection: just now
```

At this point you could add further users and control their permissions. For this tutorial, we'll skip ahead and deploy a database and its integrator.

## Provision infrastructure and operate applications

```{ggarch}
:file: ../juju.ggarch
:view: Tutorial deployment
:caption: The model holds two applications, each with one unit. Each unit has a Juju agent that runs the charm and connects to the controller. The charms exchange relation data through the controller. The MongoDB charm operates the database. The cloud badges show that the controller and both units run on the same Kubernetes cloud in this tutorial.
:alt: The model to the right of the controller contains the Data Integrator and MongoDB applications, each with one unit. A separate arrow runs from each unit to the controller. The controller and both units have cloud badges.
```

Juju deploys and operates applications in a workspace called a model. Here, the model uses the same Kubernetes cluster as the controller. A controller can also manage models on other clouds added to it.

Let's create the model that will hold our applications:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju add-model my-db-model
```

This also switches the client to that model. Juju may suggest adding an SSH key. This walkthrough uses `juju ssh --direct` through the Kubernetes API, so you don't need to add the key.

```{tip}
To monitor the deployment while you work, open three terminals and run `multipass shell my-juju-vm` in each one:

**Shell 1:** Run the tutorial commands.

**Shell 2:** Run `watch -n 1 --color juju status -m my-db-model --relations --color`. This shows application, unit, and relation status as the deployment settles. Press {kbd}`Ctrl`+{kbd}`C` to stop watching.

**Shell 3:** Run `juju debug-log -m my-db-model` to follow Juju agent and charm logs. Press {kbd}`Ctrl`+{kbd}`C` to stop.
```

Now, let's deploy, configure, and integrate two charmed applications. First, deploy [MongoDB](https://charmhub.io/mongodb-k8s) with `--trust`, as shown in the [MongoDB deployment guide for Kubernetes](https://canonical.com/data/mongodb/docs/8/how-to/deploy/via-juju-cli/#deploy-a-replica-set).

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju deploy mongodb-k8s --channel 8/stable --base ubuntu@24.04 --trust

Deployed "mongodb-k8s" from charm-hub charm "mongodb-k8s", revision 289 ...
```

[Data Integrator](https://charmhub.io/data-integrator) is a helper charm that obtains database credentials for a client. You'll use those credentials in the MongoDB shell. Deploy Data Integrator with `database-name` set to `demo` to request access to that database:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju deploy data-integrator --channel latest/stable --base ubuntu@24.04 --config database-name=demo

Deployed "data-integrator" from charm-hub charm "data-integrator", revision 418 ...
```

The charm revisions may differ from the examples. The warning that Data Integrator declares no containers is expected: it doesn't run a separate workload.

Integrate Data Integrator's `mongodb` endpoint with MongoDB's `database` endpoint. The charms use the relation to exchange the request for access and the connection details through the Juju controller:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju integrate mongodb-k8s:database data-integrator:mongodb
```

`juju integrate` prints no confirmation on success. Use model status to confirm the relation and wait for the applications to be ready. If you haven't started watching the deployment, run:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
watch -n 1 --color juju status -m my-db-model --relations --color
```

Data Integrator may report `blocked` while MongoDB starts. Wait until both applications show `active`, both units show `active` in the Workload column and `idle` in the Agent column, and the relation between `mongodb-k8s:database` and `data-integrator:mongodb` is listed. Press {kbd}`Ctrl`+{kbd}`C` to stop watching.

Time to test the results! Get the username and password issued through the relation. The example shows the two fields you'll use, with their values redacted:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju run --wait=2m data-integrator/leader get-credentials

mongodb:
  password: <password>
  username: <username>
```

If `juju run` times out, it stops waiting but doesn't cancel the task. Run `juju show-task <task-id> --watch`, replacing `<task-id>` with the ID printed by `juju run`, to wait for the same result.

Keep the credentials in your test environment. The MongoDB shell connects directly to the database using those credentials. To use the bundled shell without exposing the database, open a shell in the MongoDB workload container:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju ssh --direct --container mongod mongodb-k8s/0
```

In the container, replace `<username>` with the value of `mongodb.username` from the action result. When prompted, enter the value of `mongodb.password`:

```{terminal}
:copy:
:user:
:host:
mongosh 'mongodb://127.0.0.1:27017/demo?authSource=admin&directConnection=true' --username '<username>' --password
```

At the MongoDB prompt, write a record and read it back:

```javascript
db.smoke.replaceOne(
  { _id: "juju-demo" },
  { _id: "juju-demo", message: "hello from Juju" },
  { upsert: true }
)
db.smoke.findOne({ _id: "juju-demo" })
```

The result should contain `_id: "juju-demo"` and `message: "hello from Juju"`. You used the credentials from the relation to write and read data. Type `exit` to leave MongoDB Shell, then `exit` again to return to the VM shell.

At this point you can keep your current Juju setup to experiment further or proceed to the next section to tear things down.

## Tear everything down

```{tip}
If you only want to reclaim the VM and everything in it, skip to the VM removal step below.
```

In the VM, destroy the workload model and its demo data:

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju destroy-model my-db-model --destroy-storage

...
Model destroyed.
```

```{terminal}
:copy:
:user: ubuntu
:host: my-juju-vm
juju destroy-controller my-first-juju-controller

WARNING This command will destroy the "my-first-juju-controller" controller and all its resources


To continue, enter the name of the controller to be unregistered: my-first-juju-controller
Destroying controller
Waiting for model resources to be reclaimed
All models reclaimed, cleaning up controller machines

```

Now exit the VM shell by typing `exit`. From your host machine, stop the VM:

```{terminal}
:copy:
:user:
:host:
multipass stop my-juju-vm

```

On your workstation, permanently delete only the tutorial VM and its data:

```{terminal}
:copy:
:user:
:host:
multipass delete --purge my-juju-vm
```

For newer Multipass versions, check the [`delete` command reference](https://documentation.ubuntu.com/multipass/latest/reference/command-line-interface/delete/) for your version.

Check that `my-juju-vm` no longer appears in the list:

```{terminal}
:copy:
:user:
:host:
multipass list
```
