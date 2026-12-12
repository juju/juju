---
myst:
  html_meta:
    description: "Complete guide to managing Juju applications: deploy, configure, scale, expose, integrate, upgrade, and remove applications with charms."
---

(manage-applications)=
# How to manage applications

```{ibnote}
See also: {ref}`application`
```

(deploy-an-application)=
## Deploy an application

```{ibnote}
See also: {ref}`deploying-an-application`, {ref}`creating-peer-relations`
```

Choose a {ref}`charm or bundle <deploy-a-charm>` and select the target model. To preview a Charmhub charm or a bundle, add `--dry-run`:

```text
juju deploy mysql --dry-run
```

The Charmhub charm preview does not run all create-time checks. For a local charm file or an already uploaded local charm, **do not use `--dry-run` as a safety check**: the CLI ignores it and attempts to deploy.

To deploy the `mysql` charm as an application called `database`:

```text
juju deploy mysql database
```

If Juju reports a local resource upload error after deploying from Charmhub, inspect the application by name before retrying, even if the command also says it was deployed. If it already exists, upload the file to that application with {ref}`juju attach-resource <command-juju-attach-resource>` instead of deploying again.

To reuse a machine, check its ID with `juju status` and pass it to `--to`; Kubernetes models do not accept `--to`. For a bundle, use `--map-machines` instead. To reuse storage during a machine-model deploy, {ref}`check the charm's storage name and attachment prerequisites <attach-existing-storage-to-a-unit>` before running deploy. The charm preview does not check whether the storage can be reused.

```{ibnote}
See more: {ref}`command-juju-deploy`
```

(view-details-about-an-application)=
## View details about an application

```{ibnote}
See also: {ref}`viewing-applications`
```

Use `juju status` to see which applications exist and how their workloads are progressing. To inspect the settings of an application whose name you know, run:

```text
juju show-application database
```

Use `--format json` for JSON output. If the application is not found, check the name and model in `juju status`.

```{ibnote}
See more: {ref}`command-juju-show-application`, {ref}`command-juju-status`
```


## Set the machine base for an application

```{note}
Only for machine clouds.
```

You can only set the base for the machines provisioned by Juju for your application's units during deployment.

To do that, run the `deploy` command with the `--base` flag followed by the desired compatible base. For example:


```text
juju deploy ubuntu --base ubuntu@20.04
```

(trust-an-application-with-a-credential)=
## Trust an application with a credential

```{ibnote}
See also: {ref}`trusting-an-application`
```

Before granting trust, check what cloud access the charm needs. A trusted charm can request cloud connection details with the {ref}`credential-get hook command <hook-command-credential-get>`.

**Trust an application during deployment.** Run `deploy` with the charm name and the `--trust` flag:

```text
juju deploy <charm> --trust
```

```{ibnote}
See more: {ref}`command-juju-deploy`
```

**Trust an application after deployment.** On a machine model, run:

```text
juju trust <application>
```

On a Kubernetes model, grant trust only if the charm needs cluster-wide access. Add `--scope=cluster`:

```text
juju trust <application> --scope=cluster
```

To revoke trust on either model type, use `juju trust <application> --remove`. You do not need `--scope=cluster` to revoke trust.

```{ibnote}
See more: {ref}`command-juju-trust`
```


## Run an application action

See {ref}`action`, {ref}`manage-actions`.

(configure-an-application)=
## Configure an application

```{ibnote}
See also: {ref}`configuring-an-application`, {ref}`application-configuration`
```

Most charms ship with a sensible default configuration out of the box. However, for some use cases, it may be desirable or necessary to override the default application configuration options.

**Get values.** The way to view the existing configuration for an application depends on whether the application has been deployed or not.

- To view the configuration options of an application that you have not yet deployed,
    - if its charm is on Charmhub, inspect its Configurations page; for example: https://charmhub.io/mediawiki/configure.
    - if its charm is local on your machine, inspect its `config.yaml` file.

- To view the configuration values for a deployed application, run the `config` command followed by the name of the application. For example:

``` text
juju config mediawiki
```


````{dropdown} Example output

``` text
application: mediawiki
charm: mediawiki
settings:
  admins:
    description: Admin users to create, user:pass
    is_default: true
    type: string
    value: ""
  debug:
    description: turn on debugging features of mediawiki
    is_default: true
    type: boolean
    value: false
  logo:
    description: URL to fetch logo from
    is_default: true
    type: string
    value: ""
  name:
    description: The name, or Title of the Wiki
    is_default: true
    type: string
    value: Please set name of wiki
  server_address:
    description: The server url to set "$wgServer". Useful for reverse proxies
    is_default: true
    type: string
    value: ""
  skin:
    description: skin for the Wiki
    is_default: true
    type: string
    value: vector
  use_suffix:
    description: If we should put '/mediawiki' suffix on the url
    is_default: true
    type: boolean
    value: true
```

````

```{ibnote}
See more: {ref}`command-juju-config`
```

**Set values.** You can set configuration values for an application during deployment or later.

- To set configuration values for an application during deployment, run the `deploy` command with the `--config` flag followed by the relevant key=value pair. For example, [the `mediawiki` charm allows users to configure the `name` of the deployed application](https://charmhub.io/mediawiki/configure); below, we set it to `my media wiki`:

```text
juju deploy mediawiki --config name='my media wiki'
```

To pass multiple values, you can repeat the flag or store the values into a config file and pass that as an argument.

```{ibnote}
See more: {ref}`command-juju-deploy`
```

- To set configuration values for an application post deployment, run the `config` command followed by the name of the application and the relevant (list of space-separated) key=value pair(s). For example, [the `mediawiki` charm provides a `name` and a `skin` configuration key](https://charmhub.io/mediawiki/configure); below we set both:

``` text
juju config mediawiki name='Juju Wiki'  skin=monoblock
```

Use `--reset` to restore one or more keys to their defaults. For a value stored in a file, use `key=@path`. Updating an existing application with `config --file` is not supported.

```{ibnote}
See more: {ref}`command-juju-config`
```

(scale-an-application)=
## Scale an application

```{ibnote}
See also: {ref}`scaling`
```

(scale-an-application-vertically)=
### Scale an application vertically

For newly provisioned resources, change the application's constraints. This does not resize existing machines.

```{ibnote}
See more: {ref}`manage-constraints-for-an-application`
```

(scale-an-application-horizontally)=
### Scale an application horizontally

```{ibnote}
See also: {ref}`scaling-an-application`
```

To set the desired unit count on a Kubernetes model, pass the target count to `scale-application`. For example:

```text
juju scale-application database 3
```

Use `juju status database` to check the actual units. On machine models, {ref}`add or remove units <control-the-number-of-units>` instead.

```{ibnote}
See more: {ref}`command-juju-scale-application`
```

(make-an-application-highly-available)=
## Make an application highly available

```{ibnote}
See also: {ref}`high-availability`
```

1. Find out if the charm delivering the application supports high availability natively or not. If the latter, find out what you need to do. This could mean integrating with a load balancing reverse proxy, configuring storage etc.

```{ibnote}
See more: [Charmhub > `<your charm of interest`](https://charmhub.io/)
```

2. Scale out as usual.

```{ibnote}
See more: {ref}`scale-an-application-horizontally`
```

Check where the provider placed the units and whether the workload can tolerate losing a unit or an availability zone. Scaling out by itself does not establish high availability.

(integrate-an-application-with-another-application)=
## Integrate an application with another application

Follow the steps to {ref}`integrate applications in the same model <integrate-applications-in-the-same-model>` or {ref}`integrate applications across models <integrate-applications-across-models>`.

(manage-an-applications-public-availability-over-the-network)=
## Manage an application’s public availability over the network

```{ibnote}
See also: {ref}`exposing-an-application`
```

To expose ports opened for an endpoint on a machine model, give the endpoint and allowed sources. For example, to allow a private subnet to reach the ports for the `db-admin` endpoint:

```text
juju expose percona-cluster --endpoints db-admin --to-cidrs 10.0.0.0/24
```

Omit `--endpoints` for the default rule. If neither source option is given, that rule permits any source address the provider supports. Running `expose` again changes only the rules it names. On Kubernetes, the Service's opened ports are managed separately; these rules do not enforce source restrictions.

```{ibnote}
See more: {ref}`command-juju-expose`
```

Inspect the saved rules before attempting to narrow access:

```text
juju show-application percona-cluster
```

In `exposed-endpoints`, an empty key denotes the default rule. If that rule exists, deleting a named rule can leave the endpoint covered by the default. To clear all rules before re-adding only the ones you want, run:

```text
juju unexpose percona-cluster
```

If there is no default rule, remove just the `db-admin` rule with:

```text
juju unexpose percona-cluster --endpoints db-admin
```

```{ibnote}
See more: {ref}`command-juju-show-application`, {ref}`command-juju-unexpose`
```

(manage-constraints-for-an-application)=
## Manage constraints for an application

```{ibnote}
See also: {ref}`changing-application-constraints`, {ref}`constraint`, {ref}`list-of-constraints`
```

**Set values.** You can set constraints for an application during deployment or later.

- To set constraints for an application during deployment, run the `deploy` command with the `--constraints` flag followed by the relevant key-value pair or a quotes-enclosed list of key-value pairs. For example, to deploy MySQL on a resource that has at least 6 GiB of memory and 2 CPUs:

``` text
juju deploy mysql --constraints "mem=6G cores=2"
```

````{dropdown} More examples

On a LXD cloud, request a new container on a new machine with at least 5 GiB of memory and two CPU cores:

```text
juju deploy zookeeper --constraints "mem=5G cores=2" --to lxd
```

On AWS, limit the eligible availability zones without promising one unit per zone:

```text
juju deploy redis -n 2 --constraints zones=us-east-1a,us-east-1d
```

````

```{ibnote}
See more: {ref}`command-juju-deploy`
```

- After deployment, use `set-constraints` to replace the application's saved set. Supply each constraint you still want. For example, to keep a CPU requirement but remove the application's memory override, pass only the CPU requirement:

``` text
juju set-constraints mariadb cores=2
```


```{ibnote}
See more: {ref}`command-juju-set-constraints`
```

**Get values.** To view an application's current constraints, use the `constraints` command:

``` text
juju constraints mariadb
```

```{ibnote}
See more: {ref}`command-juju-constraints`
```

(manage-storage-for-an-application)=
## Manage storage for an application

```{ibnote}
See also: {ref}`Storage requests <storage-requests>`
```

To configure storage for an application, {ref}`find the storage names declared by its charm <find-a-charms-storage-names>`, then {ref}`request storage during deployment <request-storage-for-an-application>` or {ref}`supply storage directives during a charm refresh <refreshing-an-application-with-storage>`.

(change-space-bindings-for-an-application)=
## Change space bindings for an application

```{ibnote}
See also: {ref}`changing-application-space-bindings`
```

You can set space bindings for an application during deployment or post-deployment. In both cases you can set either a default space for the entire application or a specific space for one or more individual application endpoints or both.

- To change space bindings for an application during deployment, use the `deploy` command with the `bind` flag followed by the name of the application and the name of the default space and/or key-value pairs consisting of specific application endpoints and the name of the space that you want to bind them to. For example (where `public` is the name of the space that will be used as a default):

```text
juju deploy <application> --bind "public db=db db-client=db admin-api=public"
```

```{ibnote}
See more: {ref}`command-juju-deploy`
```

- To change space bindings for an application after deployment, use the `bind` command followed by the name of the application and the name of the default space and/or key-value pairs consisting of specific application endpoints and the name of the space that you want to bind them to. For example:

```text
juju bind <application> new-default endpoint-1=space-1
```

Check the result in {ref}`the application's details <view-details-about-an-application>`. When the provider does not support spaces, `juju bind` can return without applying the requested bindings.

```{ibnote}
See more: {ref}`command-juju-bind`
```

(upgrade-an-application)=
## Upgrade an application

```{ibnote}
See also: {ref}`refreshing-an-application`
```

To upgrade an application, {ref}`choose a new charm revision <update-a-charm>`. If the refresh needs storage changes, check {ref}`the storage prerequisites <refreshing-an-application-with-storage>` before continuing. Change application {ref}`configuration <configure-an-application>` and {ref}`trust <trust-an-application-with-a-credential>` separately from the upgrade.

```{ibnote}
See more: {ref}`command-juju-refresh`
```

(remove-an-application)=
## Remove an application

```{ibnote}
See also: {ref}`removing-an-application`, {ref}`removing-things`
```

Before confirming, {ref}`check storage ownership and backing <removing-a-unit-with-storage>`. Removing the application removes its units' attachments. `--destroy-storage` additionally requests destruction of storage those units own; machine-local data can also be lost when a machine is retired.

To list the named application's units and preview what happens to their attached storage without starting removal, run:

```text
juju remove-application kafka --dry-run
```

When you are ready to remove it, run:

```text
juju remove-application kafka
```

If the model requires confirmation or the client cannot determine the confirmation setting, Juju prompts after a successful preview. Use `--no-prompt` to skip confirmation. The controller application cannot be removed with this command; retrying does not lift that restriction.

Application removal also removes its relations. Juju marks a subordinate unit for removal when it has no live container-scoped relation left to its principal's application.

Use `juju status kafka` to monitor cleanup. Use `--force` only when ordinary cleanup cannot proceed and you have accounted for any data or resources that may be left behind.

```{ibnote}
See more: {ref}`command-juju-remove-application`
```


````{dropdown} Troubleshooting

A successful removal request starts cleanup. If a failed hook is blocking removal, diagnose the reported unit error first. Resolving a hook error does not fix a provider cleanup failure.

```{ibnote}
See more: {ref}`mark-unit-errors-as-resolved`
```

````
