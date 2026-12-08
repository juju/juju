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
See also: {ref}`Creating a model <creating-a-model>`, {ref}`Choosing a credential for a new model <choosing-a-credential-for-a-new-model>`
```

To create a workload model, use an account {ref}`with permission to add a model on the chosen cloud <creating-a-model>`. Check the region and {ref}`prepare a credential <add-a-credential>` if the cloud needs one. To name a region, use `cloud/region`. Omit the cloud only if the CLI can list exactly one cloud available to you.

```{warning}
When you name a credential, Juju uploads a matching local copy before creating the model. Check the local copy and the controller record under the model's qualifier (your username by default) so you don't overwrite material used by other models.
```

For example, to create `my-model` in `us-east-1` on `aws`:

```text
juju add-model -c my-controller my-model aws/us-east-1 --credential my-credential
```

The CLI normally selects the model it creates for your account. Use `--no-switch` to keep your current selection. Only a controller superuser can use `--owner` to choose another user's qualifier. Doing so leaves the selection unchanged and does not give that user model access; {ref}`grant access separately <manage-user-access>`. If creation reports an error after submitting the request, check the controller for the qualified name before retrying.

To supply SSH keys for a workload model, {ref}`add the keys after creation <add-an-ssh-key>`.

```{ibnote}
See more: {ref}`command-juju-add-model`
```

(view-all-the-models-available-on-a-controller)=
(list-models-on-a-controller)=
## List models on a controller

```{ibnote}
See also: {ref}`Listing models <listing-models>`
```

To list models on the current controller for which your account has a direct grant, run:

```text
juju models
```

To request the controller-wide list as a controller superuser, run `juju models --all`. Use `-c` to select another registered controller. If an expected model is missing, check the selected controller and user. If the command reports an error for an individual model, the remaining rows can still be displayed.

In the table, an asterisk marks the current model if that model is among the results.

````{dropdown} Example output

```text
Controller: localhost-localhost

Model       Cloud/Region         Type  Status     Machines  Units  Access  Last connection
controller  localhost/localhost  lxd   available         1      1  admin   1 minute ago
prod*       localhost/localhost  lxd   available         0      -  admin   never connected
test        localhost/localhost  lxd   available         0      -  admin   2 minutes ago
```

````

Use `--uuid` to add UUIDs to the table. YAML and JSON output already include them.

```{ibnote}
See more: {ref}`command-juju-models`
```

(switch-to-a-different-model)=
## Switch to a different model

To identify the current CLI selection, run:

```text
juju switch
```

The command prints the selected controller and the last model selected on it, for example `my-controller:alice/my-model`. If no model is selected on that controller, it prints just the controller. `JUJU_CONTROLLER` or the controller prefix of `JUJU_MODEL` can change which controller it reports.

You can also find the current model in `juju models` if it appears in the list: the table marks it with an asterisk.

To change the CLI's current model, give its full target. This also avoids selecting a registered controller of the same name. The CLI refuses to switch while `JUJU_MODEL` or `JUJU_CONTROLLER` is set. Unset the override first or give an explicit target to the command you intend to run.

```text
juju switch my-controller:alice/my-model
```

If a cross-controller switch fails, run `juju switch` without arguments to check the selection before issuing another command.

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

(view-details-about-a-model)=
## View details about a model

```{ibnote}
See also: {ref}`Viewing a model <viewing-a-model>`
```

To inspect a particular model, pass its identifier as a positional argument. For example:

```text
juju show-model my-controller:admin/test
```

Omit the argument to inspect the current model. You can also pass a model UUID. If you have access only through a shared grant, you may need a direct grant to retrieve details.

````{dropdown} Example output: model name and credential owner

```text
test:
  name: admin/test
  model-uuid: 9cc47d63-793b-47b6-9aa4-117ebc3ccbd8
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

To check direct grants, use the separate {ref}`model roster <list-users-of-a-model>`. To switch to a different credential, follow {ref}`Change the credential a model uses <change-the-credential-a-model-uses>`.

(configure-a-model)=
## Configure a model

```{ibnote}
See also: {ref}`Reading model configuration <reading-model-configuration>`, {ref}`Changing model configuration <changing-model-configuration>`, {ref}`List of model configuration keys <list-of-model-configuration-keys>`

See related: {ref}`configure-a-controller`
```

(configure-a-specific-model)=
### Configure a specific model

```{ibnote}
See also: {ref}`Reading model configuration <reading-model-configuration>`, {ref}`Changing model configuration <changing-model-configuration>`
```

To change an existing model, first read its settings. In these examples, replace the controller, qualifier and model name with yours:

```text
juju model-config -m my-controller:alice/my-model
```

Pass one key to read just its value. Before setting a key, check its spelling, type and applicability in the {ref}`model configuration key list <list-of-model-configuration-keys>`.

To select the model-wide default space for new applications, set {ref}`default-space <model-config-default-space>` to an existing space on the target model. An application can override that default with its own bindings. For example:

```text
juju model-config -m my-controller:alice/my-model default-space=my-space
```

To reset a setting against the model's current defaults, use `--reset`. The result can differ from the value the model received at creation. For example:

```text
juju model-config -m my-controller:alice/my-model --reset update-status-hook-interval
```

```{ibnote}
See more: {ref}`command-juju-model-config`
```

To supply settings while creating a new workload model, repeat `--config` for each YAML file or `key=value` argument:

```text
juju add-model -c my-controller my-model aws/us-east-1 --config model.yaml --config update-status-hook-interval=10m
```

```{ibnote}
See more: {ref}`command-juju-add-model`
```

(configure-all-the-models-on-a-controller)=
(set-model-defaults)=
### Set model defaults

```{ibnote}
See also: {ref}`Managing model defaults <managing-model-defaults>`, {ref}`Model configuration precedence <model-configuration-precedence>`
```

To set a cloud-wide default on an existing controller, select the cloud. For example, to set the status update interval for new models on `aws`:

```text
juju model-defaults -c my-controller --cloud aws update-status-hook-interval=10m
```

Read the cloud's defaults using the same controller and cloud:

```text
juju model-defaults -c my-controller --cloud aws
```

To set an override just for `us-east-1`, add `--region us-east-1`. To remove the override, use the same cloud and region with `--reset` and the setting name. A regional read reports explicit overrides and returns an error when none match. Use `model-config` to read the value on an existing model.

```{ibnote}
See more: {ref}`command-juju-model-defaults`
```

To seed defaults when creating a controller, use `bootstrap --model-default` (singular). Repeat the flag for each input. For example:

```text
juju bootstrap microk8s uk8s \
  --model-default logging-config="<root>=WARNING; unit=DEBUG" \
  --model-default update-status-hook-interval=60m
```

To override a default for the controller model during bootstrap, use `--config`.

```{ibnote}
See more: {ref}`command-juju-bootstrap`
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

- Check that `juju controllers` lists both controllers and that the destination knows the migrating model's cloud and region.
- Check that the destination can import the source's model export format. The destination controller's agent version must be at least as new as the migrating model's agent version. If Juju rejects the export version as too old or too new, follow the error's instruction about which controller to upgrade. If you are preparing a release upgrade, also read the {ref}`Juju upgrade guide <upgrade-your-deployment-from-36-to-41>`.
- Check that the destination has no model with the same qualified name or UUID.
- **If the model uses a credential:** Note its {ref}`cloud, owner and name <credential-names-and-owners>` on the source. Ask its owner to {ref}`inspect the destination copy <view-details-about-a-credential>` if one exists, and check that its authentication type and attributes match and that it is not revoked. If the source binding is wrong, {ref}`change the model's credential <change-the-credential-a-model-uses>` before migrating.
- If the source supports controller backups, back it up before migrating the model.
- Check that the source controller can connect to the destination controller, including across regions or network boundaries.
- **If the model is large:** Configure the reconnection rate on the destination and increase the migration agent timeout on the source. Replace the controller names in this example with your own:

```text
juju controller-config -c targetcontroller agent-ratelimit-rate=50ms agent-ratelimit-max=100
juju controller-config -c sourcecontroller migration-agent-wait-time=30m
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

  The values stay in the external store. `migrate --dry-run` does not verify that the destination has the required backends.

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
See also: {ref}`Destroying a model <destroying-a-model>`, {ref}`Removing things <removing-things>`
```

To destroy a model other than the controller model, first verify its qualified name and {ref}`list storage on that exact model <list-storage-instances>`. Persistent storage can require a decision even if it is not attached. Use `--release-storage` to keep it or `--destroy-storage` to request its destruction. You must still choose when using `--force`.

For example, after checking that no storage decision is required:

```text
juju destroy-model my-controller:alice/my-model
```

When prompted, enter the model name to confirm. Wait for `Model destroyed.`. If the controller refuses destruction because no storage choice was supplied, inspect the model before retrying; it may already be dying.

If the command is interrupted or cannot confirm removal, list models on the same controller in YAML and check for the qualified name:

```text
juju models -c my-controller --format=yaml
```

If the list reports errors or you lack direct access to the model, a missing entry does not confirm removal. A controller superuser can add `--all` to check the controller-wide list.

```{ibnote}
See more: {ref}`command-juju-destroy-model`, {ref}`command-juju-models`
```

