---
myst:
  html_meta:
    description: "Learn how to integrate Juju applications in the same model or across models, and how to suspend, resume, and remove relations."
---

(manage-relations)=
# How to manage relations

```{ibnote}
See also: {ref}`relation`
```

(add-a-relation)=
(integrate-applications)=
## Integrate applications

```{ibnote}
See also: {ref}`integrating-applications-to-create-a-relation`, {ref}`registering-a-relation-across-models`
```

For a peer relation, {ref}`deploy the application <deploy-an-application>` rather than running `integrate`.

(add-a-same-model-relation)=
(integrate-applications-in-the-same-model)=
### Integrate applications in the same model

```{ibnote}
See also: {ref}`integrating-applications-to-create-a-relation`, {ref}`matching-relation-endpoints`
```

To integrate two deployed applications in one model, check the provider and requirer endpoints. If you need to look up declared endpoints, inspect the charm, for example:

```text
juju info mysql
```

Use the metadata for the deployed charm revision. The interface is what has to match; the endpoint name is what goes on the command line.

```{ibnote}
See more: {ref}`command-juju-info`
```

If the applications `wordpress` and `mysql` have a single compatible pair in the model `blog`, let Juju select it:

```text
juju integrate -m blog wordpress mysql
```

```{ibnote}
See more: {ref}`command-juju-integrate`
```

If Juju reports several possible pairs, name the ambiguous endpoint. For example, if `mediawiki:db` has just one compatible match on `mysql` in the model `wiki`:

```text
juju integrate -m wiki mysql mediawiki:db
```

Qualify both applications if one endpoint name is not enough. Check the resulting endpoints in {ref}`model status <view-all-the-current-relations>`.

```{ibnote}
See more: {ref}`command-juju-integrate`
```

To attach a machine subordinate using the implicit endpoint, select the principal’s `juju-info` endpoint and the subordinate’s container-scoped requirer. For a principal named `database` and an `ntp` subordinate requiring `juju-info` in `production`:

```text
juju integrate -m production database:juju-info ntp:juju-info
```

Inspect {ref}`membership from a unit <inspect-relation-members>` to determine which counterpart participates.

```{ibnote}
See more: {ref}`command-juju-integrate`
```

(add-a-cross-model-relation)=
(integrate-applications-across-models)=
### Integrate applications across models

```{ibnote}
See also: {ref}`registering-a-relation-across-models`, {ref}`consuming-an-offer`
```

To integrate applications across models, use a {ref}`SAAS application <saas-application>` in the consuming model. If the offer has not yet been consumed, have the offering operator {ref}`publish the endpoint <create-an-offer>` and {ref}`grant any needed access <control-access-to-an-offer>`, then {ref}`consume the offer <consume-an-offer>`. Check the consuming model's status for the SAAS name. Its presence does not mean there is already a relation.

On different controllers, confirm the consuming controller can reach an advertised API address of the offering controller. For workload traffic through NAT, check the {ref}`source networks <set-egress-subnets-on-the-consuming-side>` separately.

To integrate the local application `reports` with the SAAS application `shared-db` in `west:clients`, select the `database` endpoint on each:

```text
juju integrate -m west:clients reports:database shared-db:database
```

Confirm the pair in the consuming model. The offering operator can {ref}`inspect its offer connection <inspect-relations-to-an-offer>`.

```{ibnote}
See more: {ref}`command-juju-integrate`
```

If you don't need to select a particular offered endpoint, you can also {ref}`integrate directly with the offer URL <integrate-with-an-offer>`. That command consumes the offer first, so the SAAS application can remain even if Juju fails to create the relation.

(view-all-the-current-relations)=
## View all the current relations

```{ibnote}
See also: {ref}`listing-relations-in-a-model`, {ref}`joining-a-relation`
```

To see the provider, requirer, interface and type in a model, request the relations table. For example, in `wiki`:

```text
juju status -m wiki --relations
```

Check both endpoint columns: an application filter can match more than one pair. Check the `Message` column for a suspension or rejected ingress request.

```{ibnote}
See more: {ref}`command-juju-status`
```

For structured output in model `wiki`:

```text
juju status -m wiki --format=yaml
```

Look under each application for its endpoint entries. For the offering side of a cross-model relation, {ref}`inspect the connections to the offer <inspect-relations-to-an-offer>` instead.

```{ibnote}
See more: {ref}`command-juju-status`
```

(get-the-relation-id)=
## Get the relation ID

```{ibnote}
See also: {ref}`relation-identity`, {ref}`listing-relations-in-a-model`, {ref}`offer-connections`
```

To identify a relation in a local or consuming model, inspect a participating unit. For example, for endpoint `database` on `reports/0` in `clients`:

```text
juju show-unit -m clients reports/0 --endpoint database
```

In `relation-info`, match the local `endpoint` and the counterpart's `related-endpoint` and `related-units` before reading `relation-id`. The `--endpoint` filter can return more than one entry. If you cannot identify a unique match, confirm the pair in {ref}`model status <view-all-the-current-relations>`. For removal, you can then supply both application endpoints instead of an ID.

```{ibnote}
See more: {ref}`command-juju-show-unit`
```

To identify the connection on the offering side, list that offer in its own model. For example, for offer `sql` in `services` on controller `east`:

```text
juju offers -m east:services sql
```

Match the connected user and endpoint, then read `Relation ID`. If necessary use structured output to distinguish consuming model UUIDs. Keep this model and ID together for any change. Suspension and resumption accept only an ID, so if two rows still match the same user, model and endpoint, do not pick a number. Work from the other model only if the operator there can uniquely identify its local relation.

```{ibnote}
See more: {ref}`command-juju-offers`
```

In the {ref}`machine-lock log <the-machine-lock-log-file>`, the `7` in `run relation-changed (7; unit: mysql/0) hook` is the relation ID in the model of the unit running the hook. Match it to a relation in that model, not the model of the named counterpart.

(inspect-relation-members)=
## Inspect relation members

```{ibnote}
See also: {ref}`relation-scope`, {ref}`relation-hooks`, {ref}`selecting-a-relation-in-a-unit-context`
```

To see the members visible to a particular unit, first identify its relation. For example, for the `monitors` endpoint on `monitor/0` in `production`:

```text
juju exec -m production --unit monitor/0 -- relation-ids monitors
```

Choose the endpoint-qualified ID for the intended relation.

```{ibnote}
See more: {ref}`command-juju-exec`, {ref}`hook-command-relation-ids`
```

If the relation on `monitor/0` is `monitors:7`, list the counterpart units from that unit’s context:

```text
juju exec -m production --unit monitor/0 -- relation-list -r monitors:7
```

For two container-scoped subordinates, check which principal each unit belongs to in model status.

```{ibnote}
See more: {ref}`command-juju-exec`, {ref}`hook-command-relation-list`
```

(check-relation-communication)=
## Check relation communication

```{ibnote}
See also: {ref}`exchanging-relation-settings`, {ref}`committing-relation-settings`, {ref}`limit-ingress-on-the-offering-side`, {ref}`selecting-a-relation-in-a-unit-context`
```

To distinguish a settings problem from a workload network problem, identify the relation in the receiving unit’s model. For example, suppose `reports/0` in `clients` expects a non-sensitive application setting named `host` from the SAAS application `shared-db` on `database:7`:

```text
juju exec -m clients --unit reports/0 -- relation-get -r database:7 --app host shared-db
```

Compare the returned value with what the writing charm should have committed. If it is missing, check the relation ID, whether the setting belongs to a unit or the application, the writer's name, and whether its hook committed. Avoid printing credentials or retrieving all settings when checking one key.

```{ibnote}
See more: {ref}`command-juju-exec`, {ref}`hook-command-relation-get`
```

If the setting arrived but the service is unusable, check its address and listener from the intended client network. Neither a settings read nor `joined` status tests that route.

(suspend-a-cross-model-relation)=
## Suspend a cross-model relation

```{ibnote}
See also: {ref}`suspending-and-resuming-a-relation`
```

To pause a connection without deleting the pair, {ref}`confirm its ID in the model you will address <get-the-relation-id>`. Check which workloads and relation-granted secrets will be affected. If offer `sql` in `east:services` shows the intended connection as ID `7`:

```text
juju suspend-relation -m east:services 7 --message "Database maintenance"
juju offers -m east:services sql
```

Check the connection status and reason. If requesting suspension for several IDs, check the state of each connection before retrying.

```{ibnote}
See more: {ref}`command-juju-suspend-relation`, {ref}`command-juju-offers`
```

(resume-a-cross-model-relation)=
## Resume a cross-model relation

```{ibnote}
See also: {ref}`suspending-and-resuming-a-relation`, {ref}`changing-access-to-an-offer`
```

To rejoin a suspended pair, check the suspension reason and {ref}`confirm its ID in the model where you will run the command <get-the-relation-id>`. To resume from the consuming model, use its own ID, not the ID shown by the offering controller. If consume permission was revoked, have the offering operator restore access first. For connection `7` on offer `sql` in `east:services`:

```text
juju resume-relation -m east:services 7
juju offers -m east:services sql
```

Check the connection until it reports `joined` or a problem that needs attention. Then check the workload service.

```{ibnote}
See more: {ref}`command-juju-resume-relation`, {ref}`command-juju-offers`
```

(remove-a-relation)=
## Remove a relation

```{ibnote}
See also: {ref}`requesting-relation-removal`, {ref}`waiting-for-relation-members-to-leave`, {ref}`data-removed-with-a-relation`
```

To disconnect two applications, check the model and both endpoints, then confirm that the workloads can lose this connection. For a temporary cross-model interruption, {ref}`suspend the relation <suspend-a-cross-model-relation>` instead. For example, if the pair is `mediawiki:db` and `mysql:mysql` in `wiki`, request ordinary removal:

```text
juju remove-relation -m wiki mediawiki:db mysql:mysql
juju status -m wiki --relations
```

Check until the pair disappears. If it persists, inspect remaining units and hook errors before forcing removal, which can bypass cleanup.

```{ibnote}
See more: {ref}`command-juju-remove-relation`, {ref}`command-juju-status`
```

To disconnect one consumer from the offering model, {ref}`identify its offering-model ID <get-the-relation-id>` first. For connection `7` on offer `sql` in `east:services`:

```text
juju remove-relation -m east:services 7
juju offers -m east:services sql
```

Check that this connection disappears, then {ref}`check the pair in the consuming model <view-all-the-current-relations>`. Cleanup can finish at different times in each model. Do not remove the offer or SAAS application just to disconnect one application.

```{ibnote}
See more: {ref}`command-juju-remove-relation`, {ref}`command-juju-offers`
```
