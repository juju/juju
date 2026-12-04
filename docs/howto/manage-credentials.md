---
myst:
  html_meta:
    description: "Add, discover and inspect cloud credentials with the Juju CLI, change a model's credential, update shared material, and remove unused copies."
---

(manage-credentials)=
# How to manage credentials

```{ibnote}
See also: {ref}`Credential <credential>`, {ref}`Terraform Provider for Juju | Manage credentials <tfjuju:manage-credentials>`
```

Before writing credentials, choose whether to target {ref}`this client, a controller, or both <client-vs-controller-credential>`.

(add-a-credential)=
## Add a credential

```{ibnote}
See also: {ref}`Registering a credential <registering-a-credential>`, [Terraform Provider for Juju | Define a credential](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#define-a-credential)
```

To use a credential on a controller, make sure the {ref}`cloud is registered there <add-a-cloud>`. Choose a new name unless you intend to replace credentials other models may already use under your account.

(add-a-machine-cloud-credential)=
(add-a-credential-for-a-machine-cloud)=
### Add a credential for a machine cloud

```{ibnote}
See also: {ref}`Credential definition <credential-definition>`, {ref}`Supported clouds <list-of-supported-clouds>`
```

Choose an authentication type supported by the cloud and obtain the corresponding material from the provider. Use {ref}`juju show-cloud <command-juju-show-cloud>` or the cloud reference to find supported types. For local LXD, first check {ref}`how Juju obtains the local credential <lxd-credential>`; this depends on access to LXD on the client machine, not on a Juju controller grant.

**Enter a credential interactively.** To store a credential on both this client and a controller, {ref}`sign in to that controller <command-juju-login>` and substitute its name for `production`:

```text
juju add-credential aws --client -c production
```

Enter the credential name and choose the region and authentication type when prompted. Supply the attributes requested for that type. Check the separate client and controller messages: a local save alone does not make the credential available to a model.

```{ibnote}
See more: {ref}`command-juju-add-credential`
```

**Add a credential from a file.** Prepare a private YAML file. For example, if you use an {ref}`EC2 instance role <ec2-credential-instance-role>` with an existing instance profile named `juju-production`, the input is:

```yaml
credentials:
  aws:
    production-deploy:
      auth-type: instance-role
      instance-profile-name: juju-production
```

To add the entries for `aws` from `credentials.yaml` to the client only:

```text
juju add-credential aws -f credentials.yaml --client
```

File import skips existing local names; use {ref}`Update a credential <update-a-credential>` to replace one. If you also select a controller, check whether you intend to replace its copy under the same name.

```{ibnote}
See more: {ref}`command-juju-add-credential`
```

**Discover a credential from the provider's local configuration.** To scan only the EC2 provider, use the provider type `ec2`. Omit it to scan all available provider types. An existing name can be overwritten in the selected store, so check the name and cloud before choosing an entry.

```text
juju autoload-credentials ec2 --client
```

Select an entry by number and choose a compatible cloud. Enter `q` when you have finished. If you selected a controller as a destination, Juju attempts the upload at that point.

```{ibnote}
See more: {ref}`command-juju-autoload-credentials`
```

````{dropdown} Example: Add a MAAS credential from a YAML file

After adding `my-maas` as a cloud, [create a MAAS API key](https://canonical.com/maas/docs/stable/how-to-guides/enhance-maas-security/#manage-api-keys). Save this credential definition as `maas-credentials.yaml`, replacing `<MAAS API key>` with your key. Keep the file private.

```yaml
credentials:
  my-maas:
    maas-admin:
      auth-type: oauth1
      maas-oauth: "<MAAS API key>"
```

Add the credential to your local client:

```text
juju add-credential --client my-maas -f ./maas-credentials.yaml
```

```{ibnote}
See more: {ref}`command-juju-add-credential`
```

````

(add-a-kubernetes-cloud-credential)=
(add-a-credential-for-a-kubernetes-cloud)=
### Add a credential for a Kubernetes cloud

```{ibnote}
See also: {ref}`Add a Kubernetes cloud <add-a-kubernetes-cloud>`
```

Juju adds a credential when you {ref}`add a Kubernetes cloud <add-a-kubernetes-cloud>`. To confirm it is on this client, use the cloud name for both arguments. For example, for `staging-k8s`:

```text
juju show-credential staging-k8s staging-k8s --client
```

```{ibnote}
See more: {ref}`command-juju-show-credential`
```

(view-all-the-known-credentials)=
(list-credential-names)=
## List credential names

```{ibnote}
See also: {ref}`Client vs. controller credential <client-vs-controller-credential>`, {ref}`Inspecting your credential contents <inspecting-your-credential-contents>`
```

To list the names on this client and in your account on the current controller, run:

```text
juju credentials
```

The results are grouped by store and by cloud. For example:

```text
Controller Credentials:
Cloud  Credentials
aws    production-deploy

Client Credentials:
Cloud  Credentials
aws    production-deploy*, staging-deploy
```

The asterisk marks a **local** default. To list only the records for your account on a particular controller, use `juju credentials -c production`, substituting your controller's name. To narrow the client list to one cloud, run `juju credentials aws --client`. A cloud name does not narrow the controller results.

```{ibnote}
See more: {ref}`command-juju-credentials`
```

(view-details-about-a-credential)=
## View details about a credential

```{ibnote}
See also: {ref}`Inspecting your credential contents <inspecting-your-credential-contents>`
```

To inspect one credential, provide **both** its cloud and its name. For a controller copy, sign in as the credential owner and substitute your controller's name for `production`:

```text
juju show-credential aws production-deploy -c production
```

Under `controller-credentials`, check the authentication type and `validity-check`. The {ref}`validity value <credential-validity>` is stored state, not a live test. Do not treat an empty model list as proof the credential is unused. Omit both positional arguments to inspect all your credentials on that controller, or add `--client` to compare with the local store.

```{warning}
Hidden values are omitted by default. Use `--show-secrets` only when you need the values and can keep the terminal, logs and any output file private. Inspect one named credential rather than disclosing every entry. Inspection output is not an input file for adding credentials.
```

```{ibnote}
See more: {ref}`command-juju-show-credential`
```

(set-or-get-the-default-credential)=
## Set or get the default credential

To select an existing local credential for future operations on `aws`, then read back the preference:

```text
juju default-credential aws production-deploy
juju default-credential aws
```

To clear the preference without deleting the credential, run `juju default-credential aws --reset`. Changing the preference on this client does not switch a model or set a controller-wide default.

```{ibnote}
See more: {ref}`command-juju-default-credential`
```

(add-a-credential-to-a-model)=
(change-the-credential-a-model-uses)=
## Change the credential a model uses

```{ibnote}
See also: {ref}`Changing a model's credential <changing-a-models-credential>`
```

To switch one model, use an account {ref}`authorised to change that model's credential <changing-a-models-credential>` and check that model changes are enabled. Choose a separately named credential under that account for the model's cloud, or {ref}`add one <add-a-credential>`. Confirm it can access the model's existing resources.

```{warning}
Inspect the controller and client copies first. If the controller lookup fails, Juju can upload the local copy before switching and overwrite material used by other models, even if the switch is refused. Resolve any lookup failure before proceeding.
```

For example, switch the AWS model `trinity` to `trinity-deploy` and inspect the model:

```text
juju set-credential -m trinity aws trinity-deploy
juju show-model trinity
```

Check the name, owner and cloud under `credential`. If the switch was refused after an upload, {ref}`inspect the controller copy <view-details-about-a-credential>` before retrying.

```{ibnote}
See more: {ref}`command-juju-set-credential`, {ref}`command-juju-show-model`
```

(update-a-credential)=
## Update a credential

```{ibnote}
See also: {ref}`Updating a credential <updating-a-credential>`, [Terraform Provider for Juju | Update a credential](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#update-a-credential)
```

Before rotating shared material, {ref}`inspect the controller credential <view-details-about-a-credential>` and confirm that the replacement is appropriate for **every** model using it. Supply the complete set of attributes: an update replaces the previous contents, not just the fields you name. If only one model needs different access, {ref}`switch that model <change-the-credential-a-model-uses>` instead.

**Update from a file.** To replace one controller credential, give the cloud and credential names and a private file containing the new material. Substitute your controller's name for `production`. Omitting the credential name selects all entries for that cloud. Omitting both names selects all entries in the file.

```text
juju update-credential aws production-deploy -f credentials.yaml -c production
```

Review the reported results before relying on the new material.

```{ibnote}
See more: {ref}`command-juju-update-credential`
```

**Update from the client copy.** If the local copy already holds the new material, upload it to the controller:

```text
juju update-credential aws production-deploy -c production
juju show-credential aws production-deploy -c production
```

The first command reads the cache; it does not prompt for new attributes. Review the credential and model results and confirm that the required cloud operation works.

```{ibnote}
See more: {ref}`command-juju-update-credential`, {ref}`command-juju-show-credential`
```

(remove-a-credential)=
## Remove a credential

```{ibnote}
See also: {ref}`Revoking a credential <revoking-a-credential>`, [Terraform Provider for Juju | Remove a credential](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-credentials/#remove-a-credential)
```

To retire a controller credential, {ref}`inspect it <view-details-about-a-credential>` and ask model administrators to {ref}`switch dependent models <change-the-credential-a-model-uses>` first. Sign in as the credential owner and substitute your controller's name for `production`. If removal reports the credential is still in use, leave the old material usable and switch the remaining models before retrying.

```text
juju remove-credential aws production-deploy -c production
```

```{ibnote}
See more: {ref}`command-juju-remove-credential`
```

To remove the independent copy on this client as well, run:

```text
juju remove-credential aws production-deploy --client
```

This also clears the local preference if it named the removed credential. To invalidate the underlying key or token in the cloud account, revoke it with the provider once its consumers have switched.

```{ibnote}
See more: {ref}`command-juju-remove-credential`
```
