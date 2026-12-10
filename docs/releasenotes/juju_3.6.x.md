---
myst:
  html_meta:
    description: "Juju 3.6 LTS release notes: new features, improvements, bug fixes for the latest long-term support version through April 2039."
---

(juju36x)=
# Juju 3.6 (LTS)
> April 2039: expected end of security and critical bug fix support

```{note}
Juju 3.6 series is LTS
```

## 🔸 **Juju 3.6.31**

This release adds Azure zone-redundant storage support and improves the
reliability of secrets, model migration, machine removal, and cross-model
relations. It also reduces memory use and database overhead for models with
large action histories.

```{note}
Juju 3.6.30 was a security release, and Juju 3.6.31 includes those fixes.
Before upgrading from 3.6.29 or earlier, read the
[Juju 3.6.30 release notes](#juju-3-6-30), including the important upgrade
information about administrator passwords and invalidated login sessions.
```

### 🚀 New features

#### Azure zone-redundant storage

Azure storage pools now support the `StandardSSD_ZRS` and `Premium_ZRS`
account types for both root disks and additional charm storage volumes, in
regions that support availability zones.

For example:

```text
juju create-storage-pool azure-zrs azure account-type=StandardSSD_ZRS
```

See more: {ref}`command-juju-create-storage-pool`

* feat(azure): add support for ZRS storage by @wallyworld https://github.com/juju/juju/pull/23894

### 🛠️ Bug fixes

#### Secret rotation and expiry

Several fixes address missed secret events in long-running agents. Watchers
now correctly merge events for different revisions of the same secret and
preserve deletion ordering. Workers also correctly re-arm timers for secret
expiry, secret rotation, and secret backend token rotation.

Expiry and backend-rotation workers can restart to resynchronise after missed
notifications. Previously, missed triggers could prevent `secret-expired` and
`secret-rotate` hooks from running until the agent was restarted.

* fix(secrets): fix watcher event merging and deletion ordering by @wallyworld https://github.com/juju/juju/pull/23891
* fix(secrets): fix secret worker timer firing and add stale watcher restart by @wallyworld https://github.com/juju/juju/pull/23901

#### Cross-controller secret consumption

Secret-change notifications now work when a Juju 4 controller consumes an
offer from a Juju 3.6 controller and supplies the offering application's token.

Kubernetes secret backend configurations now substitute an in-cluster address
for loopback endpoints when serving cross-controller consumers. This fixes
secret reads between controllers sharing a Kubernetes cluster, such as
MicroK8s. Routable cloud endpoints are unchanged.

* fix: tolerate offering app tokens for consumed secret watches by @tugudd https://github.com/juju/juju/pull/23491
* fix(secrets): patch loopback cloud endpoints for cross-controller consumers by @nvinuesa https://github.com/juju/juju/pull/23494

#### Secret consumer metadata

Secret consumer revision metadata lookups are now restricted to consumers
belonging to the caller's application. A unit can still query metadata for
peer units in the same application.

* fix(secretsmanager): scope GetConsumerSecretsRevisionInfo to the caller by @SABITHSAHEB https://github.com/juju/juju/pull/23421

#### Model migration

Agents now reliably save the target controller addresses and report migration
completion. This avoids races that could leave agents connected to the source
controller or migrations waiting indefinitely. Agents also retry connections
rejected by the target controller's rate limiter, rather than remaining
configured for the source controller.

Models on Kubernetes controllers can now be exported and migrated when they
have cross-model relations to other models on the same controller. Previously,
export failed because Juju read the controller API addresses through the
workload model's state instead of the controller model's state.

External users and JWT-authenticated clients now receive the appropriate
redirect after a model migrates.

* fix(agent): make migration success handoff reliable by @wallyworld https://github.com/juju/juju/pull/23942
* fix(agent): retry rate-limited target dials during migration by @wallyworld https://github.com/juju/juju/pull/23952
* fix: read API host ports via controller model state on export by @alesstimec https://github.com/juju/juju/pull/23583
* fix(apiserver): redirect external users for migrated models by @luci1900 https://github.com/juju/juju/pull/23664

#### Action-history performance and memory use

Models with large numbers of actions or `juju exec` tasks benefit from several
improvements:

* Unit agents discard completed action IDs instead of retaining and repeatedly
  scanning them.
* Controller watchers avoid loading action parameters, results, and progress
  messages when only metadata is needed.
* Operation status lookups read task statuses without loading full task results.
* Action pruning uses the appropriate model-scoped database index.
* Size-based pruning checks the actions collection consistently, preventing
  pruning from stopping before the configured size limit is reached.

Action result and progress APIs continue to return their full content.

* fix(uniter): prune completed actions from watcher by @xtrusia https://github.com/juju/juju/pull/23452
* fix: reduce action watcher memory and correct size pruning by @xtrusia https://github.com/juju/juju/pull/23669
* perf(state): skip task payloads when reading operation status by @xtrusia https://github.com/juju/juju/pull/23877
* fix: the Action Pruner wasn't properly leveraging indexes by @jameinel https://github.com/juju/juju/pull/23560

#### Machine removal and high availability

Forced removal of a powered-off HA controller machine can now complete without
waiting indefinitely for its controller unit. Machine and container cleanup
is also more resilient to retries, missing resources, and concurrent state
changes. Removal handles hosted units and containers through a common cleanup
process, including relation-departed processing for surviving units.

With an updated client and controller, approval to remove hosted units and
containers is separate from `--force`. The `--force` option allows cleanup to
proceed despite errors; it does not bypass required confirmation. Use
`--no-prompt` to skip confirmation. Older controllers retain the requirement to
use `--force` when removing machines with hosted units or containers.

See more: {ref}`command-juju-remove-machine`

* fix: force remove dead controller machine by @xtrusia https://github.com/juju/juju/pull/22814

#### Cross-model relation cleanup

Forced relation removal now handles dying endpoint applications, addressing
cases where applications remained stuck in `dying` with no units and a
remaining relation.

Related improvements clean up dying consumed applications, retain failed
cleanup jobs for retry, and return final transaction failures from forced
relation, SAAS, and offer removal instead of incorrectly reporting success.
Persistent inconsistencies in application relation counts still require
separate repair.

A separate fix removes a data race in remote-relation watching.

* fix(state): allow forced relation removal with dying endpoints by @xtrusia https://github.com/juju/juju/pull/23352
* fix(state): avoid race in watch remote relations by @luci1900 https://github.com/juju/juju/pull/23670

#### Authentication recovery

Controllers now retry failed JWK endpoint requests every 30 seconds rather
than waiting 15 minutes. This improves recovery when JIMM and its backing
controller restart and JIMM is initially unavailable.

* feat: retry on jwk failures by @SimoneDutto https://github.com/juju/juju/pull/23799

### Maintenance

The database sanitisation script now covers secret content and additional
sensitive fields.

* fix: update sanitize-db.py for additional items by @jameinel https://github.com/juju/juju/pull/23287

The Go toolchain has been updated to 1.26.11, along with dependency updates.

### 🗒️ Docs

Documentation updates clarify the lack of LXD firewall support, update CLI
reference pages, and fix release-note formatting and documentation build
dependencies.

* docs(lxd): document lack of firewall support by @sajoupa https://github.com/juju/juju/pull/23702
* build(docs): drop the removed rst2html package from the docs requirements by @tmihoc https://github.com/juju/juju/pull/23988
* docs: fix non-consecutive header levels and formatting in 3.6 release notes by @abogdanov85 https://github.com/juju/juju/pull/23997

Full changelog: https://github.com/juju/juju/compare/v3.6.29...v3.6.31

## 🔸 **Juju 3.6.30**

This is a security release for Juju 3.6, which includes fixes for macaroon
authentication and cloud credential permissions.
We recommend that all users running Juju 3.6 upgrade to this release as soon
as possible.

```{warning}
Upgrading to this release will log out all users, including the `admin` user
and any other controller administrators. All users will need to log in again.

Before upgrading, operators must ensure they know or can retrieve the password
for an administrator account. If the `admin` password has not been set or is not
known, set it with `juju change-user-password -c <controller> admin` while still
logged in, before upgrading. Without access to an administrator password,
operators could be locked out of the controller after the upgrade.

See more: {ref}`command-juju-change-user-password`
```

🛠️ **Bug fixes**

#### Macaroon authentication

This release separates user login macaroons from cross-model relation macaroons,
preventing cross-model relation macaroons from being used to log in as a user.
Existing user login macaroons will no longer be valid after the upgrade.

#### Cloud credential permissions

This release adds a cloud credential ownership check when creating a model.
Users without controller administrator permissions can no longer create models
using another user's cloud credentials.

## 🔸 **Juju 3.6.29**
🗓️ 30 September 2026

### 🚀 New features

#### OpenStack root disk storage pools

OpenStack now supports a named Cinder storage pool as the `root-disk-source`
constraint. Previously, this constraint accepted only `local` or `volume`.

A storage pool allows the root volume type, tag and disk bus to be configured.
For example, using a volume type available in your cloud:

```text
juju create-storage-pool fast-root cinder volume-type=Ceph_NVMe
juju deploy mysql --constraints "root-disk-source=fast-root"
```

The `tag` and `disk-bus` pool attributes apply to root disks, not additional
charm storage volumes. Additional charm storage continues to support
`volume-type`. Root disk configurations using a volume type or tag require
Nova compute API microversion 2.67.

* feat(openstack): add support for specifying additional cinder volume attributes by @wallyworld https://github.com/juju/juju/pull/23237

### 🛠️ Bug fixes

#### Cross-model relation removal and re-consumption

Several fixes improve the reliability of removing cross-model relations and
consuming an offer again after removing its SAAS application.

Calling `remove-saas` immediately after `remove-relation` could leave the
relation alive on the offering model and its offer connection count unchanged.
Juju now makes a best-effort notification, with retries, when the local relation
has already disappeared.

Further fixes address incorrect relation counts, orphaned relation records and
stale unit state after forced removal. Remote application watchers now detect
changes to offer identity and consume version, and workers check the current
application identity to reduce the risk of an old operation affecting a
replacement application.

These changes mitigate the observed teardown and re-consumption races; they do
not guarantee recovery from every forced-removal scenario.

* fix(cmr): notify offering side of relation removal to avoid race by @wallyworld https://github.com/juju/juju/pull/23152
* fix(cmr): address various cmr model corruption symptoms by @wallyworld https://github.com/juju/juju/pull/23350
* fix: reliability following CMR teardown by @manadart https://github.com/juju/juju/pull/23394

#### Repair cross-model relation records during upgrade

Upgrading to 3.6.29 includes steps to repair incorrect application relation
counts and remove orphaned relation references, relation scope and settings
records, and stale relation IDs in unit state.

Repairs are best effort. Records that cannot be safely repaired are logged for
manual attention. In particular, missing external controller reference-count
records no longer block the orphaned-relation cleanup step; the affected
relation is left for manual repair instead.

* feat: upgrade steps to repair broken cross model records by @wallyworld https://github.com/juju/juju/pull/23317
* fix: best-effort data cleanse avoids blocking upgrades by @manadart https://github.com/juju/juju/pull/23375

#### Cross-model secret change notifications

Charms consuming secrets through cross-model relations could fail to receive
secret-changed events when the offering application created a new revision.
This fixes a regression introduced in 3.6.11 and handles secret references from
older controllers that omit the source model UUID.

* fix: ensure cross model consumers see secret-changed events by @wallyworld https://github.com/juju/juju/pull/23302

#### Controller DNS addresses in offer details

Offer consumption details now include the configured `public-dns-address`.
This fixes cross-controller connections where the offering controller is
reachable through its public DNS address but its other API addresses are not
routable from the consuming controller.

* fix: add dns-name if configured to consume details by @SimoneDutto https://github.com/juju/juju/pull/23271

#### Model migration with cross-model relations

Model migration now imports offer connection details and restores remote
application relation counts, which were previously omitted during import.

* fix: import offer connnection details when migrating models by @wallyworld https://github.com/juju/juju/pull/23312

#### Goal state with broken relations

The goal-state hook tool now skips relations whose remote application record
is missing. This prevents an orphaned cross-model relation from causing calls
such as a charm's `planned_units()` to fail.

* fix: ignore broken relations for goal state by @wallyworld https://github.com/juju/juju/pull/23313

#### Database maintenance tools

A new repository script, `scripts/check-db-orphans.py`, generates transaction
JSON for cleaning up orphaned MongoDB records. The existing
`scripts/mgo-run-txn` tool has also been updated for MongoDB 4.4.30 and can
obtain connection settings directly when run on the primary controller.

These are maintenance tools for investigating and repairing affected databases,
not a routine manual step required for every upgrade.

* feat: add orphaned record cleanup script for mongo by @wallyworld https://github.com/juju/juju/pull/23310

Full changelog: https://github.com/juju/juju/compare/v3.6.28...v3.6.29

## 🔸 **Juju 3.6.28**
🗓️ 2 September 2026

### 🚀 New features

#### Google cloud supports additional disk storage types

Additional disk storage types can be specified when creating a storage pool
to provision Google cloud storage, eg

`juju create-storage-pool hyperdisk-gce gce disk-type=hyperdisk-balanced`

The additional storage types include:
- `pd-balanced`
- `pd-extreme`
- `hyperdisk-balanced`
- `hyperdisk-balanced-high-availability`
- `hyperdisk-ml`
- `hyperdisk-extreme`
- `hyperdisk-throughput`

* feat(gce): add support for new disk storage types eg hyperdisk by @wallyworld https://github.com/juju/juju/pull/22993

#### Google cloud supports image-id constraint

When deploying a charm or adding a machine to Google cloud, it is now possible
to specify an `image-id` constraint to select a specific image to use to
provision the VM instance, eg

`juju deploy postgresql --constraints "image-id=projects/ubuntu-os-cloud/global/images/ubuntu-2204-jammy-v20230920"`

The `image-id` can be an absolute path as in the above example, or a path relative
to the base image path configured for the model using the `base-image-path`
model config option.

* feat: add support for image-id constraint on google cloud by @wallyworld https://github.com/juju/juju/pull/23012

### 🛠️ Bug fixes

#### Ubuntu 26.04 support in Azure cloud

Charms with a base of Ubuntu 26.04 were not able to be deployed to Azure cloud.

* fix: add 26.04 image support to Azure by @wallyworld https://github.com/juju/juju/pull/23063

#### Model migration fixes

Issues migrating models with cross model relations were fixed. In one case, after
migrating a model containing offers, new consumers of those offers could not be
created. In the other case, migrating a model from a 2.9 controller failed if the
model contained application offers created on earlier versions of 2.9.

* fix: migrate application-named offer entities by @jameinel https://github.com/juju/juju/pull/22999
* fix(migration): ensure external controller records are updated correctly by @wallyworld https://github.com/juju/juju/pull/23079

#### Openstack controller and model upgrades failing behind a proxy

When upgrading a controller or model on Openstack behind a proxy, the upgrade
would fail due to the proxy settings not being preserved.

* fix(openstack): preserve proxy transport settings by @xtrusia https://github.com/juju/juju/pull/23080

### Other fixes

* fix(uniter): contain manifest removeDiff to the charm directory by @SABITHSAHEB https://github.com/juju/juju/pull/22912
* fix: remove stale Dqlite nodes when topology changes by @maizi-liao https://github.com/juju/juju/pull/22669
* fix: implement generate-password for K8s applications by @jameinel https://github.com/juju/juju/pull/22915
* fix: GetRemoteSecretContentInfo by @SimoneDutto https://github.com/juju/juju/pull/22973
* fix: use the correct tag when removing offer artefacts from state by @wallyworld https://github.com/juju/juju/pull/23034
* fix(azure): destroy-controller fails to delete resources in shared resource groups by @iyiguncevik https://github.com/juju/juju/pull/23038
* fix: allow vault drain token to create secrets when draining from internal backend by @iyiguncevik https://github.com/juju/juju/pull/23084

### 🗒️ Docs

This release contains some documentation improvements.

* docs: 3.6 docs improve contributor time to value by @tmihoc https://github.com/juju/juju/pull/23010
* docs(upgrade): document show-unit application-data orientation by @anvial https://github.com/juju/juju/pull/22842
* docs: minimal vsphere permissions by @SimonRichardson https://github.com/juju/juju/pull/23108
* docs: 3.6 tutorial switch to cloud init and fix watch and dollar sign issue 22069 by @tmihoc https://github.com/juju/juju/pull/22834

## 🔸 **Juju 3.6.27**
🗓️ 27 July 2026

### 🚀 New features

#### Package mongo-client script in the Juju snap

The script to connect to the Juju controller's MongoDB instance is now included in the Juju snap.
It can be run as follows:

```bash
/snap/juju/current/bin/mongo-client.sh
```

* feat: add mongo-client script to snap by @nicolasbock in https://github.com/juju/juju/pull/22353

### 🛠️ Bug fixes

#### Update sbin symlink

On Ubuntu 26.04, the `usr-is-merged` transition is complete — vanilla images
have `/sbin` as a symlink to `/usr/sbin`. Juju was writing the
`remove-juju-services` script directly to `/sbin/remove-juju-services`, which
created a real file in `/sbin` and prevented the required `sbin` -> `usr/sbin`
directory symlink from being created.

This broke critical ecosystem tooling:
* snapd bootstrap failures — snapd expects mount.fuse and mount.fuse3
in `/sbin`, but they reside in `/usr/sbin`
* LXC container crashes — LXD/LXC hardcodes `/sbin/init` and fails with
`Failed to exec "/sbin/init"` when the symlink is missing

* fix: move remove-juju-services script to /usr/sbin for usr-is-merged compatibility by @iyiguncevik in https://github.com/juju/juju/pull/22799

### Other fixes

* fix: update charmhub find featured query by @wallyworld in https://github.com/juju/juju/pull/22587
* fix(openstack): delete orphaned cinder attachments during volume destroy by @xtrusia in https://github.com/juju/juju/pull/22753
* fix: verify ca with intermediates by @SimoneDutto in https://github.com/juju/juju/pull/22931
* perf(status): optimize full status lookups by @xtrusia in https://github.com/juju/juju/pull/22699
* fix: catch mongo session Copy() panics and return an error by @wallyworld in https://github.com/juju/juju/pull/22723
* fix: populate origin hash for local charms by @luci1900 in https://github.com/juju/juju/pull/22880

### 🗒️ Docs

This release contains some documentation improvements.

* docs: correct integrate command in tutorial by @james-garner-canonical in https://github.com/juju/juju/pull/22730
* docs: 3.6 update cloud ref by @tmihoc in https://github.com/juju/juju/pull/22577
* docs: mention add-k8s --storage flag for setting default storage class by @tmihoc in https://github.com/juju/juju/pull/22802
* docs: specify endpoints in integrate self-signed-certificates postgre… by @tmihoc in https://github.com/juju/juju/pull/22804
* docs: extend secret lifecycle section to cover user-secret lifecycle by @tmihoc in https://github.com/juju/juju/pull/22816
* docs: add 5 MiB size limit note for config values read from file by @tmihoc in https://github.com/juju/juju/pull/22807
* docs: document add-k8s piping requirement for Canonical K8s by @tmihoc in https://github.com/juju/juju/pull/22809
* docs: add missing redirect for howto/manage-your-deployment/take-your… by @tmihoc in https://github.com/juju/juju/pull/22800
* docs: document manual ssh controller bootstrap issue 22572 by @tmihoc in https://github.com/juju/juju/pull/22810
* docs: fix caas-image-repo post-bootstrap changeability by @tmihoc in https://github.com/juju/juju/pull/22811
* docs: fix integrate cross-model relation help text by @tmihoc in https://github.com/juju/juju/pull/22821
* docs: document 10,000 line maximum for debug-log --lines/--limit by @tmihoc in https://github.com/juju/juju/pull/22824
* docs: add resource revision example to refresh help text by @tmihoc in https://github.com/juju/juju/pull/22826
* docs: 3.6 fix cloud ref update by @tmihoc in https://github.com/juju/juju/pull/22862

## 🔸 **Juju 3.6.25**
🗓️ 29 June 2026

### 🚀 New features

#### YubiKey support

Using a YubiKey-backed SSH key (`ed25519-sk`) with `juju ssh` is now supported.
The feature is opt-in, so after installing the Juju snap, connect the U2F interface:
```
sudo snap connect juju:u2f-devices
sudo snap connect juju:ssh-keys
```
Then use your YubiKey-backed key with `juju ssh`.
eg
```
juju ssh -i ~/.ssh/id_ed25519_sk <unit>
```

* fix(snap): add FIDO/U2F security key support for juju ssh by @iyiguncevik in https://github.com/juju/juju/pull/22661

### 🛠️ Bug fixes

#### Incorrect MAAS VM removal

In 3.6.24, Juju gained the ability to compose and deploy VMs rather than allocate
existing physical machines. Juju took ownership of the VMs and deleted them when
the machine was removed from the model.

For the case where there are VMs already existing, Juju still assumed it owned
them once they were recruited into the Juju model and allocated.
This doesn't match expectations. So now an explicit owner data tag is added to
VMs composed by Juju and only those are removed. Other VMs are simply released.

* fix: tag maas vms created by juju and delete only them by @wallyworld in https://github.com/juju/juju/pull/22700

#### Non-root user pebble notices

Juju was only processing Pebble notices for workloads running as the root user.
Now notices from all workloads are processed. Without this fix, the `pebble-custom-notice` 
hook would not be triggered for workloads running as non-root users.

*  fix(uniter): include non-root user notices in pebbleNoticer polling by @marceloneppel in  https://github.com/juju/juju/pull/22684

#### Juju status speed improvements

Running juju status on large models with many units and relations is now
approximately 3x faster.

* perf(status): optimize full status lookups by @xtrusia in https://github.com/juju/juju/pull/22686

## 🔸 **Juju 3.6.24**
🗓️ 17 June 2026

### 🚀 New features

#### MAAS VM provisioning with virt-type constraint

It's now possible for MAAS instances to be explicitly provisioned as VMs when the
constraints include `virt-type=virtual-machine`; `virt-type` is an existing
constraint used to distinguish between lxd and kvm for the lxd provider.
This extends the same concept to maas.

When `virt-type` is omitted, maas acquires a node from its pool of machines as
usual. With `virt-type=virtual-machine`, instead of relying only on the normal
allocation path, Juju now:
- composes a VM from a MAAS KVM pod
- allocates that machine to Juju as for any other machine

As with the lxd provider, using `virt-type` still results in Juju seeing a
provisioned "machine" - the constraint just influences how that machine is
created. When such a machine is deleted from the Juju model, it is not just
released but also deleted from maas. This differs from maas bare metal nodes
which are just released.

* feat(maas): support explicit VM provisioning via virtual-machine virt-type by @wallyworld in https://github.com/juju/juju/pull/22285

### 🛠️ Bug fixes

#### LXD provider fixes

There are 2 fixes to the LXD provider.
Firstly, it was possible that a reboot of a previously provisioned container
would result in the corresponding machine agent being disconnected from the
controller. This occurred after a modification to the container's resources,
such a adding a new network device.
Secondly, if the default profile did not include an eth0 device and Juju had to
add additional network devices during provisioning, any root disk constraints
were dropped.

* fix: guard against cloud init overwriting agent.conf on reboot by @wallyworld in https://github.com/juju/juju/pull/22632
* fix: do not drop root disk constraints when custom networking by @skatsaounis in https://github.com/juju/juju/pull/22473

#### OCI image repository authentication

Auth to OCI image repositories was broken due to a couple of issues,
which are fixed in this release.

* fix: include trailing / in oci repo paths when needed by @wallyworld in https://github.com/juju/juju/pull/22554
* fix: token transport for bearer token auth had a typo by @wallyworld in https://github.com/juju/juju/pull/22569

#### Model migration

When migrating a model containing cross model relations to offers hostsed on the
same controller, the relations would break because the source controller address
was not being migrated to the target controller. The fix ensures that cross model
relations to offers hosted on the original source controller continue to work
after migration.

fix: ensure external controller addresses are always migrated by @wallyworld in https://github.com/juju/juju/pull/22518

#### Kubernetes unit status reporting

When deploying a Kubernetes charm, any charm which do not explicitly set their
status are forever showing status as "Waiting" "Initialising agent". 

* fix: change how k8s unit churn is detected to avoid incorrect status by @wallyworld in https://github.com/juju/juju/pull/22498

### Other fixes

* fix: update charmhub find featured query by @wallyworld in https://github.com/juju/juju/pull/22587
* fix: handle slow upload of k8s oci image metadata by @wallyworld in https://github.com/juju/juju/pull/22553
* fix: add model tag to JWT AuthInfo by @kian99 in https://github.com/juju/juju/pull/22598
* fix: use the model's project when checking LXD version on upgrade by @nvinuesa in https://github.com/juju/juju/pull/22591
* fix(apiclient proxy): fix apiclient http transport proxy by @SimoneDutto in https://github.com/juju/juju/pull/22507
* fix: properly handle legacy k8s modeloperator labels by @wallyworld in https://github.com/juju/juju/pull/22510
* fix: when upgrading, allow for the controller app to be missing by @wallyworld in https://github.com/juju/juju/pull/22622
* feat: support adding manual clouds to a controller by @wallyworld in https://github.com/juju/juju/pull/22570

### 🗒️ Docs

This release contains some documentation improvements.

* docs: update binary download links from Launchpad to GitHub releases by @tmihoc in https://github.com/juju/juju/pull/22443
* docs: update the peer relation hook doc by @wallyworld in https://github.com/juju/juju/pull/22525
* docs: clarify secret uri, name, label by @tmihoc in https://github.com/juju/juju/pull/21689
* docs: expand the documentation for the implicit juju-info relation by @tonyandrewmeyer in https://github.com/juju/juju/pull/22373

## 🔸 **Juju 3.6.23**
🗓️ 21 May 2026

### 🚀 New features

#### Update and view application storage directives

It is now possible to update (and view) application storage directives. When
deploying a charm, the `--storage` option can be used to specify storage
directives for the application storage requirements. Before this release,
these directives could not be viewed or updated after deployment.
It is now possible to use the new `application-storage`command to perform these
actions. The command works in a similar way to the `model-config` command; when
run without any arguments, the current storage directives for the application
are shown:<br>

`juju application-storage postgresql-k8s`<br>

To update a storage directive, use similar syntax as when deploying,
for example:<br>

`juju application-storage postgresql-k8s pgdata="3G,2"`<br>

The updated storage directives do **not** cause any changes to existing storage
for already deployed units. The new directives will be applied to future storage
instances created for new units of the application.

* feat: storage resize for k8s apps by @adisazhar123 in https://github.com/juju/juju/pull/21309
* feat: display and update application storage cmd interface by @CodingCookieRookie in https://github.com/juju/juju/pull/21241
* feat: k8s storage size update by @wallyworld in https://github.com/juju/juju/pull/22388
* fix: disallow updating storage provider type by @adisazhar123 in https://github.com/juju/juju/pull/22287

#### Google cloud supports the `root-disk-source` constraint

As is supported already for other clouds, it is now possible to specify a root
disk source for Google Cloud instances using the `root-disk-source` constraint.
This allows users to specify the type of storage to be used as the source for
the root disk of provisioned instances, for example:<br>

`juju deploy nginx --constraints "root-disk-source=pd-ssd"`<br>

* feat: add support for root disk source in gce by @CodingCookieRookie in https://github.com/juju/juju/pull/22041

#### Handle proxies when retrieving CA certs

When logging into a JAAS controller, if the controller is behind a proxy,
the CA certificate retrieval process now correctly handles the proxy.

* feat: handle proxy in retrieveCACert function by @kian99 in https://github.com/juju/juju/pull/22165

#### Mongo DB upgrade script

The juju-db snap channel is read-only. In order to mediate CVE-2025-14847,
a user must upgrade the Juju controller and refresh the juju-db snap to 4.4.30.
The controller upgrade process does not automatically update the running juju-db
snap version. A script is provided which can be run against an upgraded controller
to update the juju-db snap to the required version.
The script can be found in the Juju repository and is linked below:

`https://github.com/juju/juju/blob/3.6/scripts/set-juju-db-snap-channel.sh`

* feat: add script to change the juju-db snap channel by @nicolasbock in https://github.com/juju/juju/pull/21868

### 🛠️ Bug fixes

#### K8s secrets scalability fix

A previous CVE fix for secrets on k8s changed the way RBAC artefacts were
created to allow charms to read secret revision context. On deployments with
a large number of secret access operations due to frequent hook invocations,
the number of service accounts ,role, and role bindings created could grow very
large, causing performance issues and even hitting k8s etcd limits.

A fix is implemented to maintain a hash of the secret access scope and reuse
existing service accounts, roles, and role bindings where the scope matches,
instead of creating new ones for every access.

* feat: reuse secret access tokens if scope matches by @wallyworld in https://github.com/juju/juju/pull/22399

#### Backup

`juju backup` was broken on controllers upgraded from earlier versions og Juju. 

* fix: ensure create backup works after upgrade by @wallyworld in https://github.com/juju/juju/pull/22271

#### Ensure controller application is exposed after upgrade

A previous feature which landed in 3.6.19, added better management of Juju
controller API port ingress. A key requirement is that the controller application
must be exposed for the API port to be open. However, on upgrade, the controller
application would not be exposed, resulting in the API port being closed and the
controller becoming inaccessible. This fix ensures that the controller application
is exposed as part of the upgrade process.

* fix: ensure controller app is exposed on upgrade by @wallyworld in https://github.com/juju/juju/pull/22313

#### K8s deployments support rootfs and tmpfs storage types

Using `rootfs` or `tmpfs` storage types with k8s deployments is now working,
for example:<br>

`juju deploy postgresql-k8s --storage pgdata=rootfs=1G`<br>

* fix: k8s deployment issue with rootfs and tmpfs by @CodingCookieRookie in https://github.com/juju/juju/pull/22163

#### Include machine hostnames when migrating models

Model migration was ignoring any machine hostname values - these are now
included in the migration.

* fix: migrate machine hostname by @adisazhar123 in https://github.com/juju/juju/pull/22207

### Other fixes

* fix(bundle): treat compare integral float values as ints by @raineszm in https://github.com/juju/juju/pull/22061
* feat: add support of '--file' for update-cloud by @Tony-WLB in https://github.com/juju/juju/pull/22191
* fix: gracefully handle missing storage backing status by @adisazhar123 in https://github.com/juju/juju/pull/22159
* fix: add robust not found error handling in firewallers by @wallyworld in https://github.com/juju/juju/pull/22339
* fix: add a short model id to error messages by @jameinel in https://github.com/juju/juju/pull/22269
* fix: grouping ports issue by @Deadinside101 in https://github.com/juju/juju/pull/22278

See the full list on the [Github release](https://github.com/juju/juju/releases/tag/v3.6.23).

## 🔸 **Juju 3.6.21**
🗓️ 09 Apr 2026

This is a security release for Juju 3.6, which includes fixes for a critical CVE
which allows the cloud credential for the controller model to be leaked.
We recommend that all users running Juju 3.6 upgrade to this release as soon
as possible given the critical nature of the fixes included.

### 🛠️ Bug fixes

* fix: [CVE-2026-5412](https://github.com/juju/juju/security/advisories/GHSA-w5fq-8965-c969)
* fix: [CVE-2026-5774](https://github.com/juju/juju/security/advisories/GHSA-7m55-2hr4-pw78)

See the full list on the [Github release](https://github.com/juju/juju/releases/tag/v3.6.21).

## 🔸 **Juju 3.6.20**
🗓️ 26 Mar 2026

This is a critical security and bug fix release for Juju 3.6.
We recommend that all users running Juju 3.6 upgrade to this release as soon
as possible given the critical nature of the fixes included.

### 🛠️ Bug fixes

#### Improper TLS authentication and certificate verification on Dqlite cluster
An attacker with only route-ability to the target Juju controller Dqlite cluster
endpoint may join the Dqlite cluster and then read and modify all information.
The Dqlite database stores leases used to manage leadership of application units.
The authenticated access is also a vector for DOS attacks on the cluster.<br>
**Note:** the mongo database which stores model state is not affected by this issue.

Mitigation steps (if upgrade is not possible immediately):<br>
**Option 1:** disable the HA (High Availability) controller.
If your environment does not strictly require HA, reducing the cluster to a
single controller removes the need for DQlite replication. Moreover, the port
that replicates the vulnerability should be blocked, namely 17666.<br>
**Option 2:** Restrict what IPs can communicate with port 17666, by implementing 
firewall rules to block all ingress traffic to this port. Only Juju controller
IPs should be able to connect to this port.


* fix: [CVE-2026-4370](https://github.com/juju/juju/security/advisories/GHSA-gvrj-cjch-728p)

#### Other CVEs
* fix: [CVE-2025-68152](https://github.com/juju/juju/security/advisories/GHSA-j6f6-jp3p-53mw)
* fix: [CVE-2025-68153](https://github.com/juju/juju/security/advisories/GHSA-245v-p8fj-vwm2)

### Other fixes
* fix: eventual consistency in etcd causing rbac authz failures @hpidcock
* fix(ssh): revert disable PTY allocation when remote command is provided since it broke some juju ssh use cases

See the full list on the [Github release](https://github.com/juju/juju/releases/tag/v3.6.20).

## 🔸 **Juju 3.6.19**
🗓️ 19 Mar 2026

This is a security and critical bug fix release for Juju 3.6.
Included are fixes for several CVEs, including Mongo Bleed and other vulnerabilities.
In addition, there's 2 critical bug fixes worth highlighting:
1. a fix to handle concurrent secret updates correctly
2. a fix to ensure MongoDB consistency in HA controllers

We recommend that all users running Juju 3.6 upgrade to this release as soon
as possible to benefit from the security fixes and critical bug fixes.

**Important**: upgrading to this release will not update the MongoDB version used
by existing controllers.<br>To benefit from the Mongo Bleed fixes, you will need to
bootstrap a new controller with this release and migrate your models to it.

### 🚀 New features

#### Better management of Juju controller API port ingress

Previously, the bootstrap process created a hardcoded global firewall rule
to open the controller API port `17070` to `0.0.0.0/0`.

Juju now removes this hard coded rule and instead models the API port as an
asset of the controller charm, which is opened by the controller charm itself.
The result is that the user can now use the normal expose mechanism to limit
access to the API port, for example by specifying CIDR restrictions.

eg `juju expose -m controller controller --to-cidrs 10.0.0.0/24`

* feat: limit api port access for the controller using juju expose @adglkh in https://github.com/juju/juju/pull/20682

#### Support for Ubuntu 26.04 workloads

Ubuntu 26.04 workloads are now supported for charms with a compatible base.
This means that when deploying a charm with `--base=ubuntu@26.04` will now succeed.

* chore: add support for ubuntu 26.04 @wallyworld in https://github.com/juju/juju/pull/21875

### 🛠️ Bug fixes

#### Mongo Bleed
* fix: [CVE-2025-14847](https://github.com/juju/juju/security/advisories/GHSA-29v7-rr38-wf32)
* fix: mongodb accepts unauthenticated connection https://github.com/juju/juju/security/advisories/GHSA-9j5v-49f8-cpp8

A consequence of using the new MongoDB version is that client connections are required to use a certificate
signed by the same authority as used by the server. The script used to start a mongo shell connection to the 
controller's MongoDB has been updated and can be found [here](https://discourse.charmhub.io/t/login-into-mongodb/309).

Another change is that the ability for a Juju CLI client to boostrap a controller with an older agent version is
restricted by default to agent versions which support the new, uncompromised MongoDB version. This means that the
minimum older agent version that can be specified out of the box is 3.6.19.
You can still bootstrap to an older agent version by explicitly allowing the older MongoDB version like so:

`juju bootstrap lxd --agent-version 3.6.14 --config juju-db-snap-channel 4.4/stable`

**Note:** because the default value of the `juju-db-snap-channel` config is now `4.4.30/stable`, if
you rely on a snap store proxy to serve snaps to Juju, you will need to seed the store with the updated
juju-db snap version.

#### Other CVEs
* fix: [CVE-2026-32691](https://github.com/juju/juju/security/advisories/GHSA-gfgr-6hrj-85ww)
* fix: [CVE-2026-32692](https://github.com/juju/juju/security/advisories/GHSA-89x7-5m5m-mcmm)
* fix: [CVE-2026-32694](https://github.com/juju/juju/security/advisories/GHSA-5cj2-rqqf-hx9p)
* fix: [CVE-2026-32693](https://github.com/juju/juju/security/advisories/GHSA-439w-v2p7-pggc)

#### Handle concurrent secret updates correctly
When a secret owner adds a new revision to a secret at precisely the same moment as a secret consumer
is refreshing their secret content, it was possible that the latest secret revision could be considered
as obsolete and deleted.

* fix: handle concurrent updates when marking obsolete secret revisions @wallyworld in https://github.com/juju/juju/pull/21779

#### MongoDB consistency in HA controllers
When a Juju controller opens a mongodb connection, it was querying the db version to determine
whether the database supports server side transactions. An error doing this check was ignored
with a fallback to using client side transactions. This could lead to a mismatch in transaction
handling between controllers, and potentially bugs like [intermittent disconnects](https://github.com/juju/juju/issues/21664).

Juju now always uses server side transactions so the entire pre-flight check is removed.

- chore: update juju/txn dep for sstxn checking @wallyworld in https://github.com/juju/juju/pull/21939
* fix: error in critical version preflight check ignored @hpidcock in https://github.com/juju/txn/pull/70
* fix: do not feed state watcher from txn stash @wallyworld in https://github.com/juju/juju/pull/21885

#### Handling deleted users showing offers
When displaying application offers with `show-offer`, if there were users who had previously
been granted access to the offer but have since been deleted, the result would include an incomplete
list of users.

* fix(cmr): handle deleted users in show-offer @iyiguncevik in https://github.com/juju/juju/pull/21763

### Other fixes
* fix: upgrade broken on k8s @wallyworld in https://github.com/juju/juju/issues/21979
* fix(ssh): disable PTY allocation when remote command is provided @kooltuoehias in https://github.com/juju/juju/pull/21716
* fix: deduplicate DNS in container fallback path @goldberl in https://github.com/juju/juju/pull/21738
* fix: retry caas provisioning if charm not ready @wallyworld in https://github.com/juju/juju/pull/21759
- feat: always log offending ops on transaction errors @manadart in https://github.com/juju/juju/pull/21782
* fix(k8s): delete orphaned StatefulSets before recreating to avoid PVC mismatch @marceloneppel in https://github.com/juju/juju/pull/21786
* fix: retry writing agent config during migration @SimonRichardson in https://github.com/juju/juju/pull/21821

See the full list on the [Github release](https://github.com/juju/juju/releases/tag/v3.6.19).

## 🔸 **Juju 3.6.14**

🗓️ 28 Jan 2026

This is a point release in the 3.6 LTS series focused on more accurate improving controller 
database robustness under load and JAAS login errors.

### 🚀 New features

#### Improved JAAS login error reporting

Practically, `juju login` against JAAS now surfaces the actual failure (for example, OAuth device-flow errors) instead 
of a misleading legacy error, making debugging login issues significantly easier. 

* feat(fatal-login-error): add fatal login error code and logic to tryinorderloginprovider by @SimoneDutto in https://github.com/juju/juju/pull/21541

### 🛠️ Bug fixes

#### dqlite upgrade and optimisation

Juju’s embedded dqlite has been upgraded to version **1.18.5**. And we introduce a back port of how we apply pool limits 
from the 4.x branch. The fix allows better reuse of pooled database connections under high load. 

* feat: update dqlite 1.18.5 by @SimonRichardson in https://github.com/juju/juju/pull/21656
* feat: apply db limits to prevent pool exhaustion by @SimonRichardson in https://github.com/juju/juju/pull/21649


## 🔸 **Juju 3.6.13**
🗓️ 19 Jan 2026

### 🚀 New features

#### CLI auto-completion
The transition to a strictly confined snap for the Juju CLI broke auto-completion.
This releases restores that feature.

* feat: snap terminal auto-completion by @nicolasbock in https://github.com/juju/juju/pull/21032

#### Pebble version bump

* feat: update Pebble version to v1.26.0 (latest) from v1.19.2 by @benhoyt in https://github.com/juju/juju/pull/21335

#### Read/write timeout configuration
Two new controller configuration attributes are available, which control HTTP read and write timeouts for
Juju agents:
- `http-server-read-timeout`:  the maximum duration for reading the entire HTTP request, including the body.
- `http-server-write-timeout`:  the maximum duration before timing out HTTP write operations.

The default values specify no timeouts (wait forever).

* feat: allow read and write timeouts configuration. by @marceloneppel in https://github.com/juju/juju/pull/21434

#### Model migration dry run
Using the `--dry-run` argument with model migration will run the pre-checks and stop
just before migration is initiated.

* feat: enable migrate to be dry run by @ale8k in https://github.com/juju/juju/pull/21552

### 🛠️ Bug fixes

#### LXD deployments with multiple network devices
On LXD VMs, the netplan config omitted the stanza to match on MAC address which
resulted in network interfaces failing to come up.
Where the netplan config contains multiple devices obtaining a DHCP address, the
default route metric resulted in problems for traffic egress. The netplan config
now specifies different metrics for each interface, alleviating the problem.

* fix: ensure correct netplan for multi nic lxd vm by @wallyworld in https://github.com/juju/juju/pull/21548
* fix: avoid creating duplicate default routes for vms with multiple nics by @wallyworld in https://github.com/juju/juju/pull/21549

#### LXD storage readiness
In some cases, the storage attached hook would run before storage was mounted on LXD deployments.
This caused the hook to fail. Juju now configures the jujud systemd service to wait until storage
is available before starting the jujud agent.

* fix: wait for local storage mounts before starting jujud service by @wallyworld in https://github.com/juju/juju/pull/21304

#### k8s deployments
Juju registers a mutating webhook so it can track resources created by an application.
This release contains 2 fixes to that implementation aspect.
Firstly, if a resource already contains a `managed-by` label, Juju will not overwrite it. This
fixes an issue in the 3.6.11 release.
Secondly, the webhook was registered for almost every cluster wide resource create/update event.
Juju now only listens to events for which it has an active interest, eliminating an efficiency bottleneck
and vastly improving the observed speed of non-trivial deployments. 

* fix: overriding managed-by label by @CodingCookieRookie in https://github.com/juju/juju/pull/21477
* fix: reduce the scope of the resources the mutating webhook matches on by @wallyworld in #21377

#### Fix nil pointer errors for some Juju commands
Running `juju metadata generate-image` or `kill-controller` could result in a nil pointer error.

* fix: get correct controller uuid for image metadata cli by @wallyworld in https://github.com/juju/juju/pull/21376
* fix: handle empty credential for kill-controller by @wallyworld in https://github.com/juju/juju/pull/21514
 
#### Transition to modern apt mirror config for cloud init
Where an apt mirror was specified, Juju was generating an out of date cloud init config
for the provisioned instance. The deprecated syntax stopped working and now Juju uses the
modern form of the cloud init config syntax.

* fix: use new apt mirror spec with cloud init by @wallyworld in https://github.com/juju/juju/pull/21509

#### Subordinate charm compatibility
When relating a subordinate charm to a principal charm, Juju was not validating correctly whether
the subordinate charm supports the base (OS version) that the principal charm is deployed on.
This could lead to subordinate units being deployed on incompatible bases, potentially causing runtime failures.

* fix: relation incompatible bases issue by @CodingCookieRookie in https://github.com/juju/juju/pull/21419

### Other fixes

* fix: transaction rollback handling by @manadart in https://github.com/juju/juju/pull/21370
* fix: tighten permissions on netplan config files by @wallyworld in https://github.com/juju/juju/pull/21380
* fix: enable provisioning check of manual machines to be done by the provisioning user by @ale8k in https://github.com/juju/juju/pull/20937
* fix(juju): fix silent failure when removing space with model constraints by @kooltuoehias in https://github.com/juju/juju/pull/21554

### 🗒️ Docs

This release has many doc improvements and small fixes.<br>
Besides maintenance tasks such as fixing some broken links, highlights include:

* docs: fix typos, heading levels, images in dark mode using copilot by @tmihoc in https://github.com/juju/juju/pull/21266
* docs: refactor scale docs by @CodingCookieRookie in https://github.com/juju/juju/pull/20931
* docs: fix virt-type in constraint and cloud docs by @tmihoc in https://github.com/juju/juju/pull/21269
* docs: clarify refresh on k8s by @tmihoc in https://github.com/juju/juju/pull/21287
* docs: add caveat about juju-restore tool by @tmihoc in https://github.com/juju/juju/pull/21286
* docs: clarify canonical k8s path requirements by @tmihoc in https://github.com/juju/juju/pull/21343
* docs: add link to lxd rules for bridge by @tmihoc in https://github.com/juju/juju/pull/21346
* docs: clarify revision paragraph in attach-resource by @tmihoc in https://github.com/juju/juju/pull/21345
* docs: fix metadata glitch, update multipass to cloud-init by @tmihoc in https://github.com/juju/juju/pull/21564
* docs: improve form in hook command docs by @tmihoc in https://github.com/juju/juju/pull/21497
* docs: add metadata to all non-autogenerated files by @tmihoc in https://github.com/juju/juju/pull/21447

## 🔸 **Juju 3.6.12**
🗓️ 26 Nov 2025

### 🚀 New features

#### Support for importing and attaching storage to Kubernetes units
A common use case for Kubernetes is to restore a volume from a backup and attach it to a unit.
This feature allows that use case to be supported by providing support for:
- importing a k8s persistent volume into the Juju model as a storage instance
- attaching the imported storage instance to an existing unit
- attaching the imported storage instance to a new unit

The Juju commands for importing and attaching storage work as for vm (non-k8s) models.
To import a persistent volume:
`juju import-filesystem kubernetes <pv-name> <storage-name>`
The imported storage instance can be attached to a unit using the `--attach-storage` option for `deploy` or `add-unit`:
`juju deploy postgresql-k8s --trust --attach-storage <storage-name>/<N>`
`juju add-unit postgresql-k8s --attach-storage <storage-name>/<N>`

where `<storage-name>` is the name of the storage defined by the charm
and `<N>` is the ordinal of the storage instance created by the `juju import-filesystem` command.

* feat: remove k8s attach storage feature flag by @jneo8 in https://github.com/juju/juju/pull/20634

#### Vault secrets backend mount path
Vault secret backends now support a mount path. If specified, the final path to
access secrets for a model will be `<mount-path>/<mode-name>-<model-shortuuid>`.
The mount path is specified using the `mount-path` secret backend config option.

* feat(secrets): add support for vault mount path by @wallyworld in https://github.com/juju/juju/pull/21229

#### JAAS - service account login
For JAAS, a service account login method is added using env vars.
If the env vars JUJU_CLIENT_ID and JUJU_CLIENT_SECRET are present,
they will take precedence over all other login providers.

* feat(auth): enable service account login via env vars by @ale8k in https://github.com/juju/juju/pull/20716

### 🛠️ Bug fixes

#### File handle leaks
The default behaviour of the Go HTTP client is to keep all idle connections forever. For Juju controllers
involved with cross-model relations where there's a degree of network instability (resulting in
worker restarts), this can lead to a large number of idle connections which are never closed. The end result
is that the controller accumulates an ever-increasing number of open file handles, eventually causing the
controller jujud agent to crash. The fixes below address this issue.

* fix: timeout idle fds by @jameinel in https://github.com/juju/juju/pull/21081
* fix: log all API requests not just RPC ones by @jameinel in https://github.com/juju/juju/pull/21102

#### Secrets
A few secrets issues are fixed:
- updating a secret rotation policy would fail.
- if a k8s secret resource was deleted manually, attempting to delete the secret revision
from Juju would fail.
- reading the content of a secret by label from within the same hook where an update was made
would return inconsistent results in `--refresh` were used.

* fix: handle case where external secret not found on delete by @wallyworld in https://github.com/juju/juju/pull/21058
* fix: ensure secret-get with label and refresh returns the right value by @wallyworld in https://github.com/juju/juju/pull/21228
* fix: ensure secret rotate policy can be updated by @wallyworld in https://github.com/juju/juju/pull/21220

#### Openstack
When removing units, the relevant network interfaces on all running instances were removed, instead
of interfaces on just the instance on which the unit was running.

* fix: filter ports by server by @nicolasbock in https://github.com/juju/juju/pull/20791


## 🔸 **Juju 3.6.11**
🗓️ 21 Oct 2025

This is a bug fix release primarily to address 2 regressions in the 3.6.10 release. As such, the 3.6.10 release is revoked.

The release notes below document the entire change set from 3.6.9.

As well as the regression fixes, the 3.6.11 release also contains updates to the secrets backend to improve the performance of dealing
with 1000s of secret revisions.

For a detailed list of every commit in this release, refer to the [Github 3.6.11 Release Notes](https://github.com/juju/juju/releases/tag/v3.6.11).

### 🚀 New features

#### New Google Cloud provider functionality
The Google Cloud provider gains support for various features already available on other clouds like AWS or Azure.
Specifically, the following features are now available:<br>

**VPC selection**<br>
Use the `vpc-id` model config value to select the name of the VPC to use for that model.
This is supplied when the model is added:<br>
`juju add-model mymodel --config vpc-id=myvpc`<br>
or at bootstrap for the controller model:<br>
`juju bootstrap google mycontroller --config vpc-id=myvpc`

For a VPC to be used when bootstrapping, there must be a firewall ruling allowing SSH traffic.

**Spaces support and subnet placement**<br>
Compute instances can now be provisioned such that space constraints and subnet placement can be used.
Subnet placement can use either the subnet name or subnet CIDR.<br>
eg<br>
`juju deploy mycharm --constraints="spaces=aspace"`
`juju deploy mycharm --constraints="subnet=asubnet"`
`juju deploy mycharm --constraints="subnet=10.142.0.0/16"`

**ssh-allow model config**<br>
The `ssh-allow` model config value is now supported. When specified, a firewall rule
is created to control ingress to the ssh port.<br>
eg<br>
`juju model-config ssh-allow="192.168.0.0/24"`

**Service account credentials**<br>
Similar to using instance roles on AWS or managed identities on Azure, it's now possible to use
service accounts to confer permissions to Juju controllers such that a credential secret is not required.
The service account to be used must have the following scopes:
- `https://www.googleapis.com/auth/compute`
- `https://www.googleapis.com/auth/devstorage.full_control`

If you are not on a jump host, you must bootstrap using a standard credential and specify the service account like so:<br>
`juju bootstrap google mycontroller --bootstrap-constraints="instance-role=mydevname@2@developer.gserviceaccount.com"`

If you are on a jump host, you can set up a credential using `juju add-credential google`. Select credential type
`service-account` and enter the service account email. Then bootstrap as normal:<br>
`juju bootstrap google mycontroller`

**Constrains with `image-id`**<br>
The use of the `image-id` constraint value is now supported.<br>
eg<br>
`juju deploy mycharm --constraints="image-id=someimageid"`

* feat: add vpc support to the google provider by @wallyworld in https://github.com/juju/juju/pull/20518
* feat: add support for ssh-allow model config for gce by @adglkh in https://github.com/juju/juju/pull/20511
* feat: add support for gce service account credentials by @wallyworld in https://github.com/juju/juju/pull/20585
* feat: add spaces and subnet placement for gce by @wallyworld in https://github.com/juju/juju/pull/20568
* fix: support image-id constraint for charm deployment on gce by @adglkh in https://github.com/juju/juju/pull/20591

#### Preview: support for `--attach-storage` on Kubernetes models
For this release, a feature flag needs to be used as the feature is in preview.
On the client machine used to run the Juju CLI, simply:<br>
`export JUJU_DEV_FEATURE_FLAGS=k8s-attach-storage`

The primary use case this feature is designed to solve is to provide the ability to re-use volumes that have
been restored from a backup and attach them to units when deploying or scaling. The basic steps follow the
usual import and attach workflow supported already on other clouds:
1. Import the PV into the Juju model to create a detached storage instance.
2. Use the imported storage with the `--attach-storage` option for `deploy` or `add-unit`.<br>
eg
```shell
juju import-filesystem kubernetes <mypvname>
# See the resulting detached storage instance.
juju status --storage
juju deploy postgresql-k8s --trust --attach-storage <storagename>
```

Note that if the PV to be imported still has a reference to a PVC, the `--force` option is needed when importing since the
existing claim reference will be removed.

* feat: import filesystem force option by @jneo8 in https://github.com/juju/juju/pull/20247
* feat: caas scale unit attach storage by @jneo8 in https://github.com/juju/juju/pull/20434

#### Removal of charm metrics
Charm metrics are no longer supported. This means that the `collect-metrics` and `meter-status-changed` hooks
will no longer fire and the `add-metrics` hook command becomes a no-op. In addition, the Juju CLI commands
`metrics`, `collect=metrics`, and `set-meter-status` are removed.

* feat: remove metrics and meterstatus functionality by @adisazhar123 in https://github.com/juju/juju/pull/20520

### 🗒️ Docs

Many documentation improvements have been done for this release. Highlights include:
- better support for diagrams in dark mode
- visual enhancements to tips and notes
- removal of command aliases from CLI doc to reduce clutter
- hook and storage reference doc improvements
- add missing model configuration attributes

* fix: update secret-set hook tool help by @dimaqq in https://github.com/juju/juju/pull/20567
* docs: update starter pack by @tmihoc in https://github.com/juju/juju/pull/20419
* docs: break up manage your deployment by @tmihoc in https://github.com/juju/juju/pull/20403
* docs: update tutorial cf user testing by @tmihoc in https://github.com/juju/juju/pull/20384
* docs: adds to charms best practices concerning respecting model-config  settings by @addyess in https://github.com/juju/juju/pull/20268
* docs: fix cli docs -- links and formatting by @tmihoc in https://github.com/juju/juju/pull/20451
* docs: clean up storage ref doc by @tmihoc in https://github.com/juju/juju/pull/20501
* docs: 3.6+ update see note style by @tmihoc in https://github.com/juju/juju/pull/20523
* docs: 3.6+ fix relation images in dark mode by @tmihoc in https://github.com/juju/juju/pull/20539
* docs: 3.6+ improve structure and look of our hook doc by @tmihoc in https://github.com/juju/juju/pull/20553
* docs: 3.6+ revisit information foregrounding notes  by @tmihoc in https://github.com/juju/juju/pull/20551
* docs: add caution banner for 3.5 EOL by @nvinuesa in https://github.com/juju/juju/pull/20570
* doc: remove command aliases from cli reference doc by @wallyworld in https://github.com/juju/juju/pull/20584
* feat(docs): export dark-mode SVGs in Excalidraw converter by @anvial in https://github.com/juju/juju/pull/20420
* docs: add client ref, add changes from autogen, fix formatting in ref… by @tmihoc in https://github.com/juju/juju/pull/20572
* docs: add missing model configs by @tmihoc in https://github.com/juju/juju/pull/20678
* docs: add assets and data flows to security doc by @tmihoc in https://github.com/juju/juju/pull/20731
* docs: stress the importance of secret removal by @manadart in https://github.com/juju/juju/pull/20792

### 🛠️ Bug fixes

#### Juju infrastructure
The commits below fix a regression in 3.6.10 which could in some circumstances cause a deadlock when closing
a web socket connection.
* fix: close response body when we get an error by @manadart in https://github.com/juju/juju/pull/20732
* fix: add close http body linter and address warnings by @kian99 in https://github.com/juju/juju/pull/20761
* fix: set IO deadlines without lock on websocket close by @manadart in https://github.com/juju/juju/pull/20744
* feat: tighten up API client closure by @manadart in https://github.com/juju/juju/pull/20778

#### Secrets
The commits below contain a fix to ensure obsolete secret revisions are purged from unit state, preventing unbounded
growth when individual revisions are purged. There's also a fix to secret deletion to prevent removal of secret
revisions partially matching the one asked for. Included as well are various performance improvements to better
handle 1000s of secret revisions.

* fix: add missing model-uuid index to secretRevisions by @manadart in https://github.com/juju/juju/pull/20688
* fix: secret collection indexes by @manadart in https://github.com/juju/juju/pull/20695
* fix: add a script for cleaning up unitstate by @jameinel in https://github.com/juju/juju/pull/20783
* fix: make secret-remove hook command idempotent by @wallyworld in https://github.com/juju/juju/pull/20796
* fix: purge obsolete revision from unit state when revision is removed by @wallyworld in https://github.com/juju/juju/pull/20862
* fix: allow secret-remove --revision to be called multiple times by @jameinel in https://github.com/juju/juju/pull/20806
* refactor: improve regex used to query secret artefacts in state by @wallyworld in https://github.com/juju/juju/pull/20829
* refactor: improve marking of orphaned revisions by @wallyworld in https://github.com/juju/juju/pull/20861
* refactor: optimise secret + revision metadata fetching for units by @hpidcock in https://github.com/juju/juju/pull/20878
* feat: add a script for cleaning up obsolete secrets by @jameinel in https://github.com/juju/juju/pull/20720

#### Juju refresh command
In some cases, the `juju refresh` command could panic.

* fix(refresh): fix panic in juju refresh when the channel is nil by @SimoneDutto in https://github.com/juju/juju/pull/20868

#### Openstack
The 3.6.9 release introduced a [regression](https://github.com/juju/juju/issues/20513) when running on Openstack clouds where security groups are disabled.

* fix: gracefully handle error when security group is disabled in openstack by @adisazhar123 in https://github.com/juju/juju/pull/20548

#### Google cloud
Specifying non-default disk storage using storage pools is fixed.
Using images configured for pro support is fixed.

* fix: ensure gce images are correctly configured for pro support by @wallyworld in https://github.com/juju/juju/pull/20417
* fix: set maintenance policy upon instance creation on GCE by @adglkh in https://github.com/juju/juju/pull/20509
* fix: use `disk-type` instead of `type` when querying disk type on gce by @adglkh in https://github.com/juju/juju/pull/20557

#### Kubernetes
The mutating web hook created a misnamed label on pods which cause a regression when deploying certain charms.

* fix: mutating web hook now attaches correct labels to k8s app resources by @wallyworld in https://github.com/juju/juju/pull/20774

Destroying a kubernetes controller could sometimes result in an error.

* fix: destroy/kill-controller for CAAS environs by @luci1900 in https://github.com/juju/juju/pull/20758

Deletion of applications deployed using sidecar charms now also deletes any Kubernetes resources created directly by the charm
and not managed by Juju. These include:
- custom resource definitions
- config maps
- deployments, daemonsets
- etc

Adding multiple secrets simultaneously could result in an error and this has been fixed.
Fixes for issues scaling applications:
* fix logic to only consider units >= target scale for removal, preventing inappropriate scaling during scale-up scenarios.
- only initiate scaling when all excess units (>= target) are dead.
The `credential-get` hook command now works on Kubernetes models for trusted applications the same way as for VM models.

* fix: crd resource cleanup on app removal by @CodingCookieRookie in https://github.com/juju/juju/pull/20385
* fix: caas reconcile scale up prevention by @jneo8 in https://github.com/juju/juju/pull/20479
* fix: adding multiple secrets simultaneously error by @CodingCookieRookie in https://github.com/juju/juju/pull/20401
* fix: crd cleanup on app removal for all other resouces by @CodingCookieRookie in https://github.com/juju/juju/pull/20489
* fix: allow "credential-get" to work on a K8s model by @benhoyt in https://github.com/juju/juju/pull/20428
* fix(k8s): call broker.Destroy when NewModel fails for CAAS models by @SimoneDutto in https://github.com/juju/juju/pull/20639

#### LXD
When a model is deleted, any LXD profiles created for the model and its applications are now removed.
The profile naming scheme has been updated to include a reference to the model UUID as well as name to ensure
profiles are fully disambiguated. Upon upgrade to this Juju version, existing profiles are renamed as needed.

The new profile names are of the form:<br>
`juju-<model>-<shortid>` or `juju-<model>-<shortid>-<app>-<rev>`

* fix: cleanup LXD profile when a model is deleted by @adisazhar123 in https://github.com/juju/juju/pull/20357


🥳 New Contributors:
* @addyess made their first contribution in https://github.com/juju/juju/pull/20268
* @iasthc made their first contribution in https://github.com/juju/juju/pull/19765
* @claudiubelu made their first contribution in https://github.com/juju/juju/pull/19794
* @adglkh made their first contribution in https://github.com/juju/juju/pull/20509
* @dimaqq made their first contribution in https://github.com/juju/juju/pull/20567


## 🔸 **Juju 3.6.9**
🗓️ 20 Aug 2025

### 🚀 New features

#### New cloud regions
* feat: add aws and azure regions by @adisazhar123 in https://github.com/juju/juju/pull/20087

#### Increased secret content size
The secret content size limit has been increased from 8KiB to 1MiB.
* feat(secrets): increase the allowed size for secret content to 1MiB by @wallyworld in https://github.com/juju/juju/pull/20287

#### Other features
* feat: support import-filesystem for k8s by @jneo8 in https://github.com/juju/juju/pull/19904
* feat: allow migration minion worker to follow redirects by @kian99 in https://github.com/juju/juju/pull/20133
* feat: add tags to Openstack security groups by @adisazhar123 in https://github.com/juju/juju/pull/20169
* feat: allow edge snaps to be used as official builds by @wallyworld in https://github.com/juju/juju/pull/20202

### 🛠️ Bug fixes

#### Openstack
The Openstack Neutron API endpoint was incurring excessive calls due to an inefficient query strategy.<br>
SEV flavors are deprioritised when using constraints to choose a flavor as they are not yet modelled.
* fix: inefficient security group client side filtering by @adisazhar123 in https://github.com/juju/juju/pull/19954
* fix: choose non SEV flavor for Openstack by @adisazhar123 in https://github.com/juju/juju/pull/20299

#### Azure
* fix: azure prem storage pending indefinitely by @CodingCookieRookie in https://github.com/juju/juju/pull/20122

#### LXD
The LXD provider now supports zone constraints.<br>
There are also storage fixes for deploying a charm with multiple storage requirements.
* fix: ensure zone constraints are used with lxd by @wallyworld in https://github.com/juju/juju/pull/20271
* fix: missing availability zones for lxd machines by @adisazhar123 in https://github.com/juju/juju/pull/20339
* fix: sort lxd storage by path before attaching by @wallyworld in https://github.com/juju/juju/pull/20320
* fix: make adding a disk to a lxd container idempotent by @wallyworld in https://github.com/juju/juju/pull/20269

#### Kubernetes
The memory request and limit has been reduced for the charm container and no longer uses the same (possibly large) value
that may have been required for the workload.<br>
The default image repository is now ghcr rather than docker.
* fix: reduce charm memory constraints and fill workload container requests by @CodingCookieRookie in https://github.com/juju/juju/pull/20014

#### Storage
A long occurring intermittent storage bug was fixed where sometimes storage would not be registred as attached and
charms would hang and not run the storage attached hook.
* fix: ensure filesystem attachment watcher sends all events by @wallyworld in https://github.com/juju/juju/pull/20338

#### FAN networking
If the container networking method is set to "local" or "provider", do not set up FAN networking.
* fix: do not detect fan for local or provider container networking by @wallyworld in https://github.com/juju/juju/pull/20353

#### Mitigate possible connection leak
The worker to monitor and update external controller API addreses for cross model relations could needlessly and
constantly bounce due to incorrect detection of address changes. This would cause HTTP connections to churn, possibly
contributing to observed connection / file handle leaks.
* fix: handle script runner errors and don't ignore them by @wallyworld in https://github.com/juju/juju/pull/20352
* fix: do not update external controller info unless needed by @wallyworld in https://github.com/juju/juju/pull/20398

### Other fixes
* fix: don't flush model when we have no machines by @adisazhar123 in https://github.com/juju/juju/pull/20029
* fix: machine loopback addresses not being accounted by @sombrafam in https://github.com/juju/juju/pull/19998
* fix: use correct version when bootstrapping from edge snap by @wallyworld in https://github.com/juju/juju/pull/20254
* fix: only include resource ID in error message when applying changes by @wallyworld in https://github.com/juju/juju/pull/20295
* fix: k8s model and workload container image updated to repository of target controller during model migration and upgrade by @CodingCookieRookie in https://github.com/juju/juju/pull/20267
* fix: add k8s do not follow path priority for k8s config file by @CodingCookieRookie in https://github.com/juju/juju/pull/20307
* fix: fallback to lexicographical sort if natural sort fails by @adisazhar123 in https://github.com/juju/juju/pull/20313
* fix: life worker reports wrong value by @SimonRichardson in https://github.com/juju/juju/pull/20335

🥳 New Contributors:
* @st3v3nmw made their first contribution in https://github.com/juju/juju/pull/19898
* @jneo8 made their first contribution in https://github.com/juju/juju/pull/19904
* @MattiaSarti made their first contribution in https://github.com/juju/juju/pull/20324


## 🔸 **Juju 3.6.8**
🗓️ 7 Jul 2025

### 🛠️ Bug fixes
* Fix [CVE-2025-0928](https://github.com/juju/juju/security/advisories/GHSA-4vc8-wvhw-m5gv)
* Fix [CVE-2025-53512](https://github.com/juju/juju/security/advisories/GHSA-r64v-82fh-xc63)
* Fix [CVE-2025-53513](https://github.com/juju/juju/security/advisories/GHSA-24ch-w38v-xmh8)
* fix: static-analysis by @jack-w-shaw in https://github.com/juju/juju/pull/19353
* fix: associate DNS config with interfaces as appropriate by @manadart in https://github.com/juju/juju/pull/19890
* fix: solve a model destroy issue on k8s by @wallyworld in https://github.com/juju/juju/pull/19923
* fix: include architecture and base in machine/unit metrics by @jameinel in https://github.com/juju/juju/pull/19930
* fix: 2.9 pki for go 1.24.4 by @jameinel in https://github.com/juju/juju/pull/19972
* fix: speed up status with lots of subordinates by @jameinel in https://github.com/juju/juju/pull/19964
* fix: avoid rereading controller config for every Charm by @jameinel in https://github.com/juju/juju/pull/19963
* fix: add status caching from 2.9 into 3.6 by @jameinel in https://github.com/juju/juju/pull/20012
* fix: set controller UUID in environ by @adisazhar123 in https://github.com/juju/juju/pull/19973

### 🚀 New features
* feat: token auth for migrations by @kian99 in https://github.com/juju/juju/pull/19935

### 🗒️ Docs

* docs: remove bundle phase out caveat by @tmihoc in https://github.com/juju/juju/pull/19838
* docs: combine manage deployment docs into a single doc by @tmihoc in https://github.com/juju/juju/pull/19608

## 🔸 **Juju 3.6.7**
🗓️ 9 Jun 2025

### 🛠️ Bug fixes
* fix: use pebble v1.19.1 by @jameinel in https://github.com/juju/juju/pull/19791
* fix: data race in state pool by @SimonRichardson in https://github.com/juju/juju/pull/19816
* fix: charm-user path in docs by @nsklikas in https://github.com/juju/juju/pull/19821
* fix: slice access without guard causes panic by @SimonRichardson in https://github.com/juju/juju/pull/19820
* fix: associate DNS config with interfaces as appropriate by @manadart in https://github.com/juju/juju/pull/19890

🥳 New Contributors:
* @nsklikas made their first contribution in https://github.com/juju/juju/pull/19821

## 🔸 **Juju 3.6.6**
🗓️ 29 May 2025

### 🚀 New features
* feat(secrets): handle NotFound errors in secret backend during `RemoveUserSecrets` by @ca-scribner in [#19169](https://github.com/juju/juju/pull/19169)
* feat: open firewall ports for SSH server  proxy by @kian99 in [#19180](https://github.com/juju/juju/pull/19180)
* feat(ssh): public key authentication for ssh server by @SimoneDutto in [#18974](https://github.com/juju/juju/pull/18974)
* feat: sshtunneler package by @kian99 in [#19285](https://github.com/juju/juju/pull/19285)
* feat: transaction op logging by @manadart in [#19762](https://github.com/juju/juju/pull/19762)

### 🛠️ Bug fixes
* fix: always create K8s unit virtual host key by @kian99 in [#19503](https://github.com/juju/juju/pull/19503)
* fix: model defaults validation by @manadart in [#19462](https://github.com/juju/juju/pull/19462)
* fix: detailed health errors for probe by @jameinel in [#19670](https://github.com/juju/juju/pull/19670)
* fix: broken enable-ha on azure due to a panic caused by a nil pointer  by @wallyworld in [#19695](https://github.com/juju/juju/pull/19695)
* fix: ssh-tunneler worker failure on k8s provider by @kian99 in [#19729](https://github.com/juju/juju/pull/19729)
* fix: warn on dropped error by @MggMuggins in [#19532](https://github.com/juju/juju/pull/19532)

🥳 New Contributors:
* @matthew-hagemann made their first contribution in [#19436](https://github.com/juju/juju/pull/19436)
* @abbiesims made their first contribution in [#19575](https://github.com/juju/juju/pull/19575)
* @MggMuggins made their first contribution in [#19532](https://github.com/juju/juju/pull/19532)

## 🔸 **Juju 3.6.5**
🗓️ 14 Apr 2025

### 🚀 New features
* feat(ssh-server-worker): add feature flag for ssh jump server by @SimoneDutto in [#19364](https://github.com/juju/juju/pull/19364)
* feat: add facade to resolve virtual hostname by @SimoneDutto in [#18995](https://github.com/juju/juju/pull/18995)
* feat: retrieve unit host keys by @ale8k in [#18973](https://github.com/juju/juju/pull/18973)
* feat(state): add state method for ssh connection requests by @SimoneDutto in [#19212](https://github.com/juju/juju/pull/19212)
* feat(state): add cleanup for expired ssh connection requests by @SimoneDutto in [#19239](https://github.com/juju/juju/pull/19239)
* feat(sshworker): add max concurrent connections to ssh server by @SimoneDutto in [#19236](https://github.com/juju/juju/pull/19236)
* feat(ssh-conn-req-facades): add controller and client facade to interact with ssh conn requests by @SimoneDutto in [#19301](https://github.com/juju/juju/pull/19301)
* feat(ssh-server-worker): set unit hostkey for target host by @SimoneDutto in [#19299](https://github.com/juju/juju/pull/19299)

### 🛠️ Bug fixes
* fix(apiserver): avoid splitting untrusted data by @jub0bs in [#18971](https://github.com/juju/juju/pull/18971)
* fix(charmhub): resolve misleading output for info by @leyao-daily in [#19084](https://github.com/juju/juju/pull/19084)
* fix: login to jaas controller by @kian99 in [#19136](https://github.com/juju/juju/pull/19136)
* fix: avoid restart loop of ssh server worker by @kian99 in [#19152](https://github.com/juju/juju/pull/19152)
* fix(bootstrap): support instance-role when bootstrapping by @xtrusia in [#19204](https://github.com/juju/juju/pull/19204)
* fix: facade restriction for "sshserver" facade by @ale8k in [#19220](https://github.com/juju/juju/pull/19220)
* fix(applicationoffer): fix authorization check for list/show offers by @alesstimec in [#19287](https://github.com/juju/juju/pull/19287)
* fix: split model migration status message by @SimonRichardson in [#19255](https://github.com/juju/juju/pull/19255)
* fix: update to use ctrl state & return public key in ssh wire format base64 std encoded by @ale8k in [#19324](https://github.com/juju/juju/pull/19324)
* fix: prevent retry of a successful phase by @SimonRichardson in [#19257](https://github.com/juju/juju/pull/19257)
* fix: close possible leak in ext controller worker by @wallyworld in [#19311](https://github.com/juju/juju/pull/19311)
* fix: revert pull request #19287  by @SimoneDutto in [#19395](https://github.com/juju/juju/pull/19395)
* fix: k8s cloud reuse across controllers by @hpidcock in [#19298](https://github.com/juju/juju/pull/19298)

🥳 New Contributors:
* @sinanawad made their first contribution in [#19179](https://github.com/juju/juju/pull/19179)
* @ahmad-can made their first contribution in [#18784](https://github.com/juju/juju/pull/18784)
* @pamudithaA made their first contribution in [#19155](https://github.com/juju/juju/pull/19155)
* @vlad-apostol made their first contribution in [#19261](https://github.com/juju/juju/pull/19261)
* @alexdlukens made their first contribution in [#19390](https://github.com/juju/juju/pull/19390)

## 🔸 **Juju 3.6.4**
🗓️ 11 Mar 2025

### 🚀 New features
* feat(security): add SECURITY.md for reporting security issues by @anvial in [#18245](https://github.com/juju/juju/pull/18245)
* feat(charmhub): add revision support for info command by @leyao-daily in [#18676](https://github.com/juju/juju/pull/18676)
* feat: add virtual host keys to state by @kian99 in [#18829](https://github.com/juju/juju/pull/18829)
* feat: add support for trust token based authentication on remote LXD  by @nvinuesa in [#18626](https://github.com/juju/juju/pull/18626)
* feat: virtual host keys upgrade step by @kian99 in [#18941](https://github.com/juju/juju/pull/18941)
* feat: ssh server facade and plug in by @ale8k in [#19019](https://github.com/juju/juju/pull/19019)

### 🛠️ Bug fixes
* fix: replicaset update after removing a primary controller in HA by @nvinuesa in [#18965](https://github.com/juju/juju/pull/18965)
* fix: container resource export by @Aflynn50 in [#18898](https://github.com/juju/juju/pull/18898)
* fix(state/charm.go): fix for AddCharmMetadata buildTxn by @alesstimec in [#18990](https://github.com/juju/juju/pull/18990)
* fix(apiserver): avoid splitting untrusted data by @jub0bs in [#18970](https://github.com/juju/juju/pull/18970)
* fix(shallow-copy-addrs): fix shallow copy before shuffle by @SimoneDutto in [#19017](https://github.com/juju/juju/pull/19017)
* fix: avoid error when change for a Pebble notice has been pruned by @benhoyt in [#18981](https://github.com/juju/juju/pull/18981)
* fix: get model info authorization by @alesstimec in [#18959](https://github.com/juju/juju/pull/18959)
* fix: change jaas snap mount path by @kian99 in [#19062](https://github.com/juju/juju/pull/19062)
* fix: install aws cli and creds for tests needing aws ec2 cli by @wallyworld in [#19072](https://github.com/juju/juju/pull/19072)
* fix: login after logout with OIDC by @kian99 in [#19079](https://github.com/juju/juju/pull/19079)
* fix: worker leaking in TestManfioldStart of the SSH server worker by @ale8k in [#19102](https://github.com/juju/juju/pull/19102)

🥳 New Contributors:
* @network-charles made their first contribution in [#19063](https://github.com/juju/juju/pull/19063)
* @andogq made their first contribution in [#19023](https://github.com/juju/juju/pull/19023)


## 🔸 **Juju 3.6.3**
🗓️ 27 Feb 2025

### 🚀 New features
* feat(secrets): add support for using besoke k8s secret backends by @wallyworld in [#18599](https://github.com/juju/juju/pull/18599)
* feat(secrets): add token refresh support to k8s secret backend by @wallyworld in [#18639](https://github.com/juju/juju/pull/18639)
* chore: bump Pebble version to v1.18.0 by @james-garner-canonical in [#18752](https://github.com/juju/juju/pull/18752)
* feat: log MAAS device removals by @manadart in [#18705](https://github.com/juju/juju/pull/18705)
* feat: debug log when we can not find an image by @SimonRichardson in [#18666](https://github.com/juju/juju/pull/18666)
* feat(config): ssh server configuration options by @ale8k in [#18701](https://github.com/juju/juju/pull/18701)
* feat: add hostname parsing by @kian99 in [#18821](https://github.com/juju/juju/pull/18821)
* feat(sshserver worker): adds a base skeleton ssh server worker by @ale8k in [#18627](https://github.com/juju/juju/pull/18627)

### 🛠️ Bug fixes
* fix: juju debug-log --replay and --no-tail by @CodingCookieRookie in [#18601](https://github.com/juju/juju/pull/18601)
* fix: dangling state trackers by @SimonRichardson in [#18611](https://github.com/juju/juju/pull/18611)
* fix: close state pool item on release by @SimonRichardson in [#18614](https://github.com/juju/juju/pull/18614)
* fix(bootstrap): fix bootstrap mirror bug on noble by @jack-w-shaw in [#18659](https://github.com/juju/juju/pull/18659)
* fix: remove server side constraints by @CodingCookieRookie in [#18674](https://github.com/juju/juju/pull/18674)
* fix: support older agents with new k8s secet backend config by @wallyworld in [#18623](https://github.com/juju/juju/pull/18623)
* fix: google model destruction when missing model firewall by @hpidcock in [#18536](https://github.com/juju/juju/pull/18536)
* fix: change String method of intValue to display value not pointer by @CodingCookieRookie in [#18683](https://github.com/juju/juju/pull/18683)
* fix: panic in debug-log by @jack-w-shaw in [#18688](https://github.com/juju/juju/pull/18688)
* fix(jaasbakery): fix RefreshDischargeURL by @ale8k in [#18563](https://github.com/juju/juju/pull/18563)
* fix(ci): fix relation departing unit test on aws by @nvinuesa in [#18715](https://github.com/juju/juju/pull/18715)
* fix(tests): add workaround for checking output of discourse-k8s charm action by @anvial in [#18718](https://github.com/juju/juju/pull/18718)
* fix(simpleconnector): fix connect() method of simple connector to handle DialOptions by @ale8k in [#18358](https://github.com/juju/juju/pull/18358)
* fix: allow setting provisioning info for dying machine by @manadart in [#18500](https://github.com/juju/juju/pull/18500)
* fix: disambiguate k8s artefacts used for juju secrets by @wallyworld in [#18675](https://github.com/juju/juju/pull/18675)
* fix: backport azure image lookup fix by @anvial in [#18745](https://github.com/juju/juju/pull/18745)
* fix: cleanup k8s secret artefacts on model deletion by @wallyworld in [#18673](https://github.com/juju/juju/pull/18673)
* fix: find azure address prefix from new api result; by @ycliuhw in [#18776](https://github.com/juju/juju/pull/18776)
* fix: add recent introduced aws regions to update public clouds by @CodingCookieRookie in [#18774](https://github.com/juju/juju/pull/18774)
* fix: reflecting watcher in error handling by @hpidcock in [#18791](https://github.com/juju/juju/pull/18791)
* fix: upgrade go version to 1.23.6 to address GO-2025-3447 vuln by @nvinuesa in [#18832](https://github.com/juju/juju/pull/18832)
* fix: correctly handle path segments in controller URL by @kian99 in [#18703](https://github.com/juju/juju/pull/18703)
* fix: allow authorized external users to add clouds by @alesstimec in [#18858](https://github.com/juju/juju/pull/18858)
* fix: use after release by @SimonRichardson in [#18868](https://github.com/juju/juju/pull/18868)
* fix: parse corrected spelling of gratuitous-arp in Netplan by @manadart in [#18918](https://github.com/juju/juju/pull/18918)
* fix: correct case of JSON/YAML field name for FilesystemInfo.Attachments by @benhoyt in [#18931](https://github.com/juju/juju/pull/18931)
* fix(applicationoffers): handle permission validation correctly by @gfouillet in [#18928](https://github.com/juju/juju/pull/18928)
* fix: ensure 'app.kubernetes.io/name' label is set for user secrets by @wallyworld in [#18950](https://github.com/juju/juju/pull/18950)
* fix: GetModelInfo method by @alesstimec in [#18922](https://github.com/juju/juju/pull/18922)
* fix: copy mgo session when bulk deleting secrets by @wallyworld in [#18953](https://github.com/juju/juju/pull/18953)

🥳 New Contributors:
* @lengau made their first contribution in [#18670](https://github.com/juju/juju/pull/18670)
* @rthill91 made their first contribution in [#18656](https://github.com/juju/juju/pull/18656)
* @samuelallan72 made their first contribution in [#18365](https://github.com/juju/juju/pull/18365)
* @YanisaHS made their first contribution in [#18903](https://github.com/juju/juju/pull/18903)


## 🔸 **Juju 3.6.2**
🗓️ 21 Jan 2025

### 🚀 New features
* feat: add relation-model-get hook command by @wallyworld in [#18444](https://github.com/juju/juju/pull/18444)

### 🛠️ Bug fixes
* fix: poor error message validating constraints by @CodingCookieRookie in [#18447](https://github.com/juju/juju/pull/18447)
* fix: do not set provider addresses for manually provisioned machines by @manadart in [#18535](https://github.com/juju/juju/pull/18535)
* fix: juju ssh enforcing port 22 by @CodingCookieRookie in [#18520](https://github.com/juju/juju/pull/18520)
* fix: improve error messages for register --replace by @wallyworld in [#18513](https://github.com/juju/juju/pull/18513)
* fix: cater for leadership change during secret drain by @wallyworld in [#18556](https://github.com/juju/juju/pull/18556)


## 🔸 **Juju 3.6.1**
🗓️ 11 Dec 2024

### 🚀 New features
* feat: bump pebble version to v1.17.0 by @benhoyt in [#18462](https://github.com/juju/juju/pull/18462)
* feat(cmd-register): prevent replacing existing controller if logged in by @ca-scribner in [#18079](https://github.com/juju/juju/pull/18079)
* feat: remove upgradesteps API client by @manadart in [#18374](https://github.com/juju/juju/pull/18374)
* feat: do not require upgradesteps API for migrations by @manadart in [#18387](https://github.com/juju/juju/pull/18387)

### 🛠️ Bug fixes
* fix: do not fail probes during controller outage by @hpidcock in [#18468](https://github.com/juju/juju/pull/18468)
* fix: allow `refresh --base` to pivot a charm by @jameinel in [#18215](https://github.com/juju/juju/pull/18215)
* fix: fix bootstrap issue on k8s snap by @wallyworld in [#18366](https://github.com/juju/juju/pull/18366)
* fix: azure panic by @jack-w-shaw in [#18345](https://github.com/juju/juju/pull/18345) [#18346](https://github.com/juju/juju/pull/18346) [#18371](https://github.com/juju/juju/pull/18371)
* fix: qualify azure role definition with subscription by @wallyworld in [#18438](https://github.com/juju/juju/pull/18438)
* fix(ha): ignore virtual IP CIDR/32 by @gfouillet in [#18297](https://github.com/juju/juju/pull/18297)
* fix(logforwarder): add Close method to LogStream interface by @gfouillet in [#18278](https://github.com/juju/juju/pull/18278)
* fix(state): add assertion on the number of relations when adding relations by @alesstimec in [#18288](https://github.com/juju/juju/pull/18288)
* fix: fallback to env config when no base set by @SimonRichardson in [#18355](https://github.com/juju/juju/pull/18355)
* fix(login): use nil instead of empty user tag for NewLegacyLoginProvider by @gfouillet in [#18290](https://github.com/juju/juju/pull/18290)
* fix(ec2): remove auto assigned public IP when constraint is false by @nvinuesa in [#18432](https://github.com/juju/juju/pull/18432)


## 🔸 **Juju 3.6.0**
🗓️ 26 Nov 2024

### 🚀 New features
* Rootless charms on k8s
* Azure managed identities
* Idempotent Secrets
* The default base was bumped up to noble 24.04

### 🛠️ Bug fixes
See the full list in these milestone pages:
* [RC2](https://launchpad.net/juju/3.6/3.6-rc2)
* [RC1](https://launchpad.net/juju/3.6/3.6-rc1)
