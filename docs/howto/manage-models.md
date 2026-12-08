---
myst:
  html_meta:
    description: "Comprehensive guide to managing Juju models: create, configure, switch between, export, import, migrate, and remove models."
---

(manage-models)=
# How to manage models

```{ibnote}
See also: {ref}`model`
```

(add-a-model)=
## Add a model

```{ibnote}
See also: {ref}`Choosing a credential for a new model <choosing-a-credential-for-a-new-model>`
```

To create a model on AWS and switch to it, use an account {ref}`with access to add a model on that cloud <choosing-a-credential-for-a-new-model>` and choose a {ref}`usable credential for AWS <add-a-credential>`. When you name a credential, Juju uploads any matching local copy and can replace shared material on the controller. Check which copy contains the material you intend to use before running the command.

```text
juju add-model payments aws --credential production-deploy
```

```{ibnote}
See more: {ref}`command-juju-add-model`
```

You can also select a different controller or model configuration, or leave the current model selected. The `--owner` flag sets the model-name qualifier, not a grant. To give that user access, {ref}`grant it separately <manage-user-access>`.

## View all the models available on a controller

To get a list of all the models in the current controller, use the `models` command:

```text
juju models
```

The current model will be denoted with an asterisk.

````{dropdown} Example output

```text
Controller: localhost-localhost

Model       Cloud/Region         Type  Status     Machines  Units  Access  Last connection
controller  localhost/localhost  lxd   available         1      1  admin   1 minute ago
prod*       localhost/localhost  lxd   available         0      -  admin   never connected
test        localhost/localhost  lxd   available         0      -  admin   2 minutes ago
```

````

By passing various options you can filter by controller, get a time stamp, output to a specific format, etc.

```{ibnote}
See more: {ref}`command-juju-models`
```

(switch-to-a-different-model)=
## Switch to a different model

**Identify the current model.** To identify the current model, run the `switch` command with no arguments:

```text
juju switch
```

This will show the current controller, user, and model in a `<controller>:<user>/<model>` format.

````{dropdown} Example output

````text
localhost-localhost:admin/test
```

````

Alternatively, run `juju models`; your current model is the model with an asterisk!

**Switch to a different model.** To change from the current model to a different model, use the `switch` command followed by the target model name in a `<controller>:<user>/<model` format:

```text
juju switch <controller>:<admin>/<model>
```

The command also allows you to specify the target controller in an abbreviated form by omitting one or more of the components. However, for important operations, we recommend you specify the model in the unambiguous form shown above.


```{ibnote}
See more: {ref}`command-juju-switch`
```

(view-the-status-of-a-model)=
## View the status of a model

To see the status of a model and everything inside of it, run the `status` command:

```text
juju status
```

````{dropdown} Example output

```text
Model  Controller           Cloud/Region         Version  SLA          Timestamp
test   localhost-localhost  localhost/localhost  4.0.15   unsupported  16:07:52+01:00

Model "admin/test" is empty.
```

````

By passing various options you can also specify a model, see the output in color formatting or with additional sections for relations or storage, watch the status for a given duration, etc.

```{ibnote}
See more: {ref}`command-juju-status`
```

## View details about a model

To view detailed information about a specific model, use the `show-model`  command followed by the model name. For example:

```text
juju show-model test
```

````{dropdown} Example output: model name and credential owner

```text
test:
  name: admin/test
  short-name: test
  credential:
    name: localhost
    owner: alice
    cloud: localhost
    validity-check: valid
```

````

In `admin/test`, `admin` qualifies the model name. Under `credential`, `owner: alice` identifies the user who owns the credential on this controller.

Use the {ref}`model's backend summary <model-secret-backend-summary>` for model details, or {ref}`check the selected backend <check-model-secret-backend>` to find where new revisions will go.

By passing options you can also specify a format, an output file, etc.

```{ibnote}
See more: {ref}`command-juju-show-model`
```

To replace the credential used by an existing model, {ref}`change the model's credential <change-the-credential-a-model-uses>`.

(configure-a-model)=
## Configure a model

```{ibnote}
See also: {ref}`model-configuration`, {ref}`list-of-model-configuration-keys`

See related: {ref}`configure-a-controller`
```

The procedure for how to configure a model differs slightly depending on whether you are interested in the configuration of a specific model or rather of all the models on a controller.

### Configure a specific model

**Set values.** You can set the configuration for a model both while you are creating the model and later.

- To set it for the `controller` model during control creation, use the `bootstrap` command with the `--config` option followed by the desired configuration, for example:

```text
juju bootstrap --config image-stream=daily localhost lxd-daily
```


- To set it for any other (workload) model while creating it, use the `add-model` command with the `--config` flag followed by the desired configuration:

```text
juju add-model mymodel --config image-stream=daily
```

- To set it for any model -- whether `controller` or otherwise -- after the model has already been created, use the `model-config` command followed by the desired configuration. For example, below we set the default space binding for all the applications on the model to 'myspace':

```text
juju model-config default-space=myspace
```

```{caution}
Juju does not currently check that the provided key is a valid setting, so make sure you spell it correctly.
```

In all cases, the configuration can be passed in the form of a space-separated list of key-value pairs or in the form of a YAML configuration file, and you can also use it to overwrite (e.g., with a null value) or to reset existing values, among other things.


```{important}
If you're trying to pass multiple configurations using the `--config` flag, make sure to repeat the flag for every configuration.
```

```{ibnote}
See more:  {ref}`command-juju-bootstrap` > `--config`, {ref}`command-juju-add-model` > `config`, {ref}`command-juju-model-config`
```

**Get values.** You can get the configuration of a model at any time by running the `model-config` command without any argument, as below:

``` text
juju model-config
```

By using various flags of this command you can also target a specific model or key, choose a different output format, etc.

```{ibnote}
See more: {ref}`command-juju-model-config`
```

### Configure all the models on a controller

**Set values.** You can set the default configuration values for all the models on a controller either during controller creation or after.

- To set model configuration defaults during controller creation, use the `bootstrap` command with the `--model-defaults` flag followed by the desired configuration(s), for example, as below. This will affect the `controller` model and any subsequent (workload) model during controller creation.

```{important}
For the `controller` model you can override `--model-defaults` through `--config`. See more: {ref}`configure-a-controller`.
```

```text
juju bootstrap microk8s uk8s \
  --model-defaults logging-config="<root>=WARNING; unit=DEBUG" \
  --model-defaults update-status-hook-interval="60m"
```

By passing various flags you can also target a specific cloud or cloud region, pass the configuration(s) in the form of a yaml file, reset keys, etc.

```{ibnote}
See more: {ref}`command-juju-bootstrap` > `model-defaults`
```

- To set model configuration defaults *after* controller creation, use the `model-defaults` command followed by the desired configuration. This willl affect any models created from that point onwards.

```text
juju model-defaults ftp-proxy=10.0.0.1:8000
```

```{important}
These defaults can be overridden, on a per-model basis, during the invocation of the `add-model` command (option `--config`) as well as by resetting specific options to their original defaults through the use of the `model-config` command (option `--reset`).
```

```{ibnote}
See more: {ref}`command-juju-model-defaults`
```

**Get values.** At any point, you can get the default configuration values for all the models on a controller by running the `model-defaults` command, as below:

```text
juju model-defaults
```

Just as before, by using various flags you can filter by a specific cloud or cloud region, or see the value for a specific key, etc.

```{ibnote}
See more: {ref}`command-juju-model-defaults`
```

(manage-constraints-for-a-model)=
## Manage constraints for a model

```{ibnote}
See also: {ref}`constraint`
```

**Set values.** You can set constraints for the `controller` model during controller creation or to regular models at any other point.

 ```{note}
**To set constraints for just the `controller` application in the `controller` model *only*:** Use the `bootstrap` command with the `--bootstrap-constraints` flag. See more: {ref}`manage-constraints-for-a-controller`.
```

- To apply a constraint to the entire `controller` model during controller creation, run the `bootstrap` command with the `--constraints` option. Below we use it to ensure that every machine has 4GiB memory.

```text
juju bootstrap --constraints mem=4G aws
```

```{ibnote}
See more: {ref}`command-juju-bootstrap`
```

- To set constraints for a regular model, run the `set-model-constraints` command followed by the desired key-value pair, as in the example below. This will affect all new resources provisioned for the model.

```text
juju set-model-constraints mem=4G
```

```{tip}
To reset a constraint key to its default value, run the command with the value part empty (e.g., `juju set-model-constraints mem= `).
```

```{ibnote}
See more: {ref}`command-juju-set-model-constraints`
```

**Get values.** To get constraint values for the current model, run the `model-constraints` command, as below:

```text
juju model-constraints
```

By using various flags, you can specify a model (e.g., `-m controller`, to view constraints for the controller model), an output file, etc.

```{ibnote}
See more: {ref}`command-juju-model-constraints`
```

(restrict-commands-on-a-model)=
## Restrict commands on a model

**Disable commands.** To disable commands for the current model, run the `disable-command` followed by the name of the command group that you want to restrict and, optionally, a message. For example, the code below disables the ability to destroy the model and its controller:

```text
juju disable-command destroy-model ""Check with SA before destruction.""
```

```{ibnote}
See more: {ref}`command-juju-disable-command`
```

**View a list of the disabled commands.** To see which command groups have been disabled for a model, run the `disabled-commands` command:

```text
 juju disabled-commands
```

```{ibnote}
See more: {ref}`command-juju-disabled-commands`
```

**Enable commands.** To lift command restrictions, run `enable-command` followed by the command group that you want to enable. For example, the code below re-allows people to destroy the model and its controller.

```text
juju enable-command destroy-model
```

```{ibnote}
See more: {ref}`command-juju-enable-command`
```

(upgrade-a-model)=
## Upgrade a model

```{ibnote}
See more: {ref}`upgrade-your-deployment`
```

A model upgrade affects the version of Juju (Juju machine and unit agents) on all the Juju machines in the model.

First, prepare for the upgrade:

-  Ensure the controller has already been upgraded. See more: {ref}`upgrade-a-controller`.
-  Ensure the models that are to be upgraded are in good working order (`juju status`).

Then, perform the upgrade. How you upgrade a model depends on whether you'd be crossing patch versions (e.g., `4.0.14` -> `4.0.15`) or rather minor (e.g., `4.0` -> `4.1`) or major versions (e.g., `3.6` -> `4.0`).

- To upgrade the current model across patch versions, use the `upgrade-model` command:

```text
juju upgrade-model
```

By using various flags, you can specify an agent stream, agent version, etc., or you can even perform a dry run, to simulate what would happen if you upgraded.

```{important}
This procedure can also be used to upgrade a controller model.
```

```{ibnote}
See more: {ref}`command-juju-upgrade-model`
```

- To upgrade a model's minor or major version, use model migration. First, bootstrap a controller of your target version, migrate your model to that controller, and then do `upgrade-model` on the new controller.

```{important}
This procedure cannot be used to upgrade a controller model.
```

```{ibnote}
See more: {ref}`migrate-a-model`
```

When you're done, verify that the model has been succesful by running the `status` command. If the output looks wrong, you will have to do some investigation.

`````{dropdown} Troubleshooting

````{dropdown} Error: some agents have not upgraded to the current model version

When the running agent software that is more than 1 patch point behind the targeted upgrade version the upgrade process will abort.

One very common reason for "agent version skew" is that during a previous upgrade the agent could not be contacted and, therefore, was not upgraded along with the rest of the agents.

To overcome this situation you may force the upgrade by ignoring the agent version check:

``` text
juju upgrade-model --ignore-agent-versions
```

````

````{dropdown} Unit agent has not restarted after upgrade

It may occur that an agent does not restart upon upgrade. One thing that may help is the inspection and modification of its `agent.conf` file. Comparing it with its file before upgrading can be very useful.

Installing a different or modified configuration file will require a restart of the daemon. For example, for a machine with an ID of ‘2’:

```text
juju ssh 2 'ls -lh /etc/systemd/system/juju*'
```

This will return something similar to:

```text
-rwxr-xr-x 1 root root 326 Jun 29 19:02 /etc/systemd/system/jujuagentd-machine-2-exec-start.sh
-rw-r--r-- 1 root root 284 Jun 29 19:02 /etc/systemd/system/jujuagentd-machine-2.service
```

Therefore, if the agent for machine ‘2’ is not coming up you can connect to the machine in this way:

```text
juju ssh 2
```

Then modify or restore the agent file (`/var/lib/juju/agents/machine-2/agent.conf`), and while still connected to the machine, restart the agent:

```text
sudo systemctl restart jujuagentd-machine-2
```

````

`````

(migrate-a-model)=
## Migrate a model

```{ibnote}
See also: {ref}`checking-relations-during-model-migration`
```

```{important}
Migrating Juju<4 models to a Juju 4 controller will not work in Juju 4.0.0 but should be possible in future Juju 4 versions.
```

Model migration is the movement of a model from one controller to another.

Check the units and their relations before migration. After transfer, check cross-model connections and the workloads that use them from both models; migration prechecks do not test the workload route.

Migration is used to upgrade models across minor or major versions. Migration is also useful for load balancing: If a controller hosting multiple models reaches capacity, you can move the busiest models to a new controller, reducing load without affecting your applications.

A controller model cannot be migrated.


**Prepare for migration.**

- Verify that the source and destination controllers are both known to the Juju client (i.e., they show up in the `juju controllers` output) and located in the same cloud environment.
- Verify that the version of Juju running on the destination controller is the same or newer than the version on the source controller.
- Verify that the destination controller does not have any model with the same name as the name of the model you want to migrate to it.
- **If the model uses a credential:** Note its {ref}`cloud, owner and name <credential-names-and-owners>` on the source. Ask its owner to {ref}`inspect the destination copy <view-details-about-a-credential>` if one exists, and check that its authentication type and attributes match and that it is not revoked. If the source binding is wrong, {ref}`change the model's credential <change-the-credential-a-model-uses>` before migrating.
- Back up the source controller.
- **If the destination controller is on a different region or VPC:** Ensure that the destination controller has direct connectivity to the source controller.
- **If the model is large:** Configure the destination controller to throttle the reconnection rate for the agents running for each machine and unit in the model and increase the migration agent timeout time.  For example:

```text
juju controller-config agent-ratelimit-rate=50ms
juju controller-config agent-ratelimit-max=100
juju controller-config migration-agent-wait-time=30m
```

```{ibnote}
See more: {ref}`controller-config-agent-ratelimit-rate`, {ref}`controller-config-agent-ratelimit-max`, {ref}`controller-config-migration-agent-wait-time`
```

- Check the destination accounts before migrating. The CLI checks that the source model's local usernames exist on the destination. If the source model reports external users, the CLI requires matching identity-provider URLs. The destination rejects imported users with disabled accounts. Arrange access for the intended users. Migration does not copy their local passwords.
- **Check secret backends, even for a model with no secrets yet.** On the source, {ref}`check the model's selection <check-model-secret-backend>` and {ref}`inspect existing revision locations <check-secret-backend-movement>`. The target controller must have the selected backend by name and be able to resolve every named backend still referenced by a revision. During a backend change these names can differ.

  For each named external backend, check the registration on the target. For example:

  ```text
  juju show-secret-backend -c targetcontroller myvault
  ```

  If it is missing, have a target controller superuser {ref}`register the same store <add-a-secret-backend>`. For a Vault registration called `myvault`, use a configuration file that connects the target to the existing values:

  ```text
  juju add-secret-backend -c targetcontroller myvault vault --config vault_config.yaml
  ```

  Migration from Juju 4.1 matches backend names and rewrites revision references to the target's IDs. It does not copy external values. Matching IDs were a requirement of the legacy importer, not a reason to pass `--import-id` here. A successful `migrate --dry-run` does not perform the migration worker's target backend checks.

**Migrate the model.** To migrate a model on the current controller to a destination controller, use the `migrate` command followed by the name of the model and the name of the destination controller, as below:

```text
juju migrate <model> <destination controller>
```

You can monitor progress from the output of the `status` command run against the source model. You may want to use a command such as `watch` to automatically refresh the status output, rather than manually running status each time:

```text
watch --color -n 1 juju status --color
```

In the output, a 'Notes' column is appended to the model overview line at the top of the output. The migration will step through various states, from 'starting' to 'successful'.

The 'status' section in the output from the `show-model` command also includes details on the current or most recently run migration. It adds extra information too, such as the migration start time, and is a good place to start if you need to determine why a migration has failed.

This section will look similar to the following after starting a migration:

```text
status:

current: available

since: 23 hours ago

migration: uploading model binaries into destination controller

migration-start: 21 seconds ago
```

Migration time depends on the complexity of the model, the resources it uses, and the capabilities of the backing cloud.

If failure occurs during the migration process, the model, in its original state, will be reverted to the original controller.

When the migration has completed successfully, the model will no longer reside on the source controller. It, and its applications, machines and units, will be running on the destination controller.

Inspect the migrated model with the `status` command:

```text
juju status -m <destination-controller>:<model>
```

```{ibnote}
See more: {ref}`command-juju-migrate`
```

````{dropdown} Troubleshooting

```{dropdown} Error: model users are disabled on the target controller

If the error ends with `are disabled on the target controller`, check the usernames in the message. Have an administrator {ref}`re-enable the intended accounts <command-juju-enable-user>` on the destination or {ref}`withdraw their model access <command-juju-revoke>` on the source before retrying. Creating a user with the model's name qualifier does not resolve a disabled account.

```

```{dropdown} Troubleshooting: Credential errors during model migration

Read the migrating model's binding on the source with {ref}`juju show-model <command-juju-show-model>`, for example `juju show-model source:payments`. Under `credential`, record the cloud, owner and name. Ask **that owner** to {ref}`inspect the controller credential <view-details-about-a-credential>` on the destination. For example, for the AWS credential `production-deploy` owned by Alice, Alice runs `juju show-credential aws production-deploy -c destination`. A controller superuser running the same command under a different account cannot verify Alice's record.

- `is revoked on the target controller` or `is revoked` during import: the destination credential with that identity is revoked.
- `auth type mismatch` or `attribute mismatch` during import: the destination credential with that identity has different material.

If only this model needs different material, choose a separately named credential that can access its existing resources. Verify its name and contents on the source controller before {ref}`switching only the source model <change-the-credential-a-model-uses>`. Verify the model's new binding before retrying migration. A credential imported on the destination before a later failure can remain there; a failed transfer alone is not a reason to remove it.

```

```{dropdown} Error: migration: 'aborted, removing model from target controller: machine sanity check failed, 1 error found'

This error occurs when the machines known by Juju differ from the ones the underlying cloud reports (e.g., a LXD cloud still sees a container that has been removed from Juju). The solution is to check the cloud and resolve the difference (i.e., continuing with the previous example, to delete the container from the LXD cloud as well).

```
````

(destroy-a-model)=
## Destroy a model

```{ibnote}
See also: {ref}`removing-things`
```

{ref}`Check storage before destroying the model <removing-a-unit-with-storage>`. Even unprovisioned or unattached model-scoped backing can require a decision: `--release-storage` releases it from Juju, whereas `--destroy-storage` requests destruction. `--force` makes neither choice.

To remove a model, along with any associated machines and applications, use the `destroy-model` command followed by the name of the model:

```text
juju destroy-model <model>
```

The command has a variety of flags that you can use to skip the confirmation, to rush through the destruction without waiting for each step to complete, to release or destroy any persistant storage on the model, etc., or even to force destroy the model, ignoring any errors (not recommended as it might leave behind unresolved issues).

```{ibnote}
See more: {ref}`command-juju-destroy-model`
```

