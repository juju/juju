---
myst:
  html_meta:
    description: "Juju relations: endpoint matching, unit membership, relation settings and the lifecycle of same-model and cross-model relations."
---

(relation)=
# Relation

```{ibnote}
See also: {ref}`Juju CLI | Manage relations <manage-relations>`, {external+tfjuju:ref}`Terraform Provider for Juju | Manage relations <manage-relations>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Relation between application endpoints
:caption: Units join an existing relation through their application’s endpoint. Here frontend/0 and frontend/1 share one relation with the database application; adding frontend/2 does not create another relation.
:alt: The db port on the frontend application and the server port on the database application are the two ends of one highlighted relation. Both frontend units use that same pair of endpoints.
```

In Juju, a **relation** is a connection that lets {ref}`charms <charm>` exchange settings through their {ref}`application endpoints <application-endpoint>`. Integrating two applications creates a relation between a provider endpoint and a requirer endpoint. A {ref}`peer relation <creating-peer-relations>` uses one endpoint on a single application. The {ref}`scope <relation-scope>` determines which {ref}`units <unit>` can participate. In a cross-model relation, a local application connects to the {ref}`SAAS application <saas-application>` for an {ref}`offer <offer>`. Juju {ref}`registers the counterpart in the offering model <registering-a-relation-across-models>`. Each {ref}`model <model>` has its own {ref}`relation ID <relation-identity>`.

(relation-identification)=
(relation-identity)=
## Relation identity

```{ibnote}
See also: {ref}`Juju CLI | Get the relation ID <get-the-relation-id>`
```

The controller assigns each relation a numeric ID in its model and a UUID. A {ref}`cross-model relation <cross-model-relation>` has the same UUID on both sides but each model assigns its own number. An ID from another model can select an unrelated connection.

A relation key identifies the endpoints: `application:endpoint` for a peer, or `requirer:endpoint provider:endpoint` for two applications, regardless of the order in which the user specifies them. A hook identifies the same instance by its local endpoint name and model-local number, for example `database:7`.

(relation-taxonomy)=
(relation-endpoints)=
## Relation endpoints

An application participates in a relation through an endpoint declared by its charm or supplied by Juju. When two applications integrate, the provider and requirer use endpoints with the same interface. A peer relation uses one endpoint on a single application.

The placement of those endpoints determines whether the relation connects models, and the endpoint scopes determine which units can participate:

| Question | What to look for |
|---|---|
| How many endpoints? | One peer endpoint, or a provider and a requirer on different applications (a non-peer relation). |
| Which units participate together? | Global or container {ref}`scope <relation-scope>`. A subordinate application can have both kinds of endpoint. |
| Where are the applications? | Both in one model, or in different models connected through an {ref}`offer <creating-an-offer>`. Either the provider or the requirer can offer an endpoint. |

(non-peer-relation)=
(non-subordinate-relation)=
(non-cross-model-relation)=
(matching-relation-endpoints)=
### Matching relation endpoints

```{ibnote}
See also: {ref}`Juju CLI | Integrate applications in the same model <integrate-applications-in-the-same-model>`
```

For two different applications, Juju matches the interface declared by the provider to the same interface on the requirer. The endpoint names can differ. A name identifies an endpoint on its application; an interface describes the data the charms agree to exchange.

1. For each application Juju considers the named endpoint, or all endpoints if the user names only the application.
2. Juju keeps compatible provider–requirer pairs. A container-scoped endpoint needs a subordinate application on at least one side. Peer endpoints are never candidates.
3. If several pairs match but exactly one uses no implicit endpoint, Juju selects that pair. Otherwise the user must choose among the matching pairs by naming endpoints.

A relation in one model has both applications in that model. Two principal applications there can form an ordinary relation through their global endpoints.

(the-implicit-juju-info-relation-endpoint)=
(attaching-through-the-implicit-juju-info-endpoint)=
#### Attaching through the implicit `juju-info` endpoint

Juju supplies a global `provides` endpoint named `juju-info` with interface `juju-info`. It is not a charm declaration or an entry in the charm's list of declared endpoints. A {ref}`subordinate machine charm <subordinate-charm>` can declare a container-scoped `requires` endpoint with that interface to accompany a principal that has no suitable charm-specific endpoint. The subordinate chooses its own endpoint name.

For example, a machine time service such as [`ntp`](https://charmhub.io/ntp) can attach this way. Selecting the principal's `juju-info` endpoint explicitly avoids selecting a competing charm-defined pair.

(peer-relation)=
(creating-peer-relations)=
### Creating peer relations

```{ibnote}
See also: {ref}`Juju CLI | Deploy an application <deploy-an-application>`
```

Creating an application creates one global peer relation for each endpoint its charm declares under `peers`. Units of that application can store settings there and exchange them with other units, for example to coordinate {ref}`high availability <high-availability>`. Scaling changes membership; the relation already exists when the application has just one unit.

**Who can do this:** The controller creates peer relations as part of application creation.

(relation-participation)=
## Relation participation

A relation belongs to the applications. Each unit enters or leaves its own view of that relation.

(subordinate-relation)=
(relation-scope)=
### Relation scope

```{ibnote}
See also: {ref}`Juju CLI | Inspect relation members <inspect-relation-members>`
```

A relation is global unless either endpoint has container scope. On a global relation, a unit can see participating counterparts throughout the other application, or the other participating units of its own application on a peer relation.

Container scope restricts unit membership to the same principal unit. A principal and its subordinate see each other. If two subordinate applications are related, their units on principal `database/0` see each other but not their counterparts on `database/1`, even if both principals share a machine. A subordinate's unit number need not match the principal's number. Entering container scope can {ref}`bring up the subordinate on the principal <subordinate-charm>`.

```{ggarch}
:file: ../juju.ggarch
:view: Unit membership by relation scope
:caption: Both principal units, database/0 and database/1, run on the same machine. In global scope, monitor/2 sees both audit units. In container scope, it sees only audit/4, the audit unit on its own principal.
:alt: Two panels compare the same three subordinate units. In global scope, arrows run from monitor/2 to audit/4 and audit/7. In container scope, only the arrow to audit/4 remains; both units are on database/0.
```

This membership determines which counterpart's join, departure or unit settings can trigger a {ref}`relation hook <relation-hooks>`. It does not change when the leader changes. Application settings apply to the endpoint as a whole, not just to units grouped under one principal. An application settings change can trigger a hook with no remote unit.

(joining-a-relation)=
### Joining a relation

```{ibnote}
See also: {ref}`Juju CLI | View all the current relations <view-all-the-current-relations>`
```

A new two-application relation starts alive with status `joining`. A unit can enter scope while both the unit and the relation are alive. A leader entering scope can report `joined`. That status does not say that every unit has joined, processed its hooks or reached the workload service.

**Who can do this:** The unit agent enters scope on behalf of its unit; a leader reports the relation status.

(relation-databag)=
(relation-data)=
(relation-settings)=
## Relation settings

Relation settings are string keys and values. On each relation, every participating unit has its own settings, and each application has a separate set shared across its units. A second relation between the same applications has independent settings; distinguish the two by their {ref}`relation IDs <relation-identity>`. For sensitive values, grant access to a {ref}`secret <charm-secret>` instead of putting the value in relation settings.

(permissions-around-relation-databags)=
(exchanging-relation-settings)=
### Exchanging relation settings

```{ibnote}
See also: {ref}`Juju CLI | Check relation communication <check-relation-communication>`
```

Units exchange settings through their Juju agents and the controller. An agent fetches the named unit's or application's settings as needed and can reuse a previous read. After {ref}`cross-model registration <registering-a-relation-across-models>`, Juju also publishes changed application settings, unit settings and departures between models.

| Settings | What a participating unit can do |
|---|---|
| Its own unit settings | Read and change them. A read during the same hook can see a staged change. |
| Its own application's settings | Only the leader can change them and read its staged changes back. Other units can read the committed settings by specifying their application's name. A peer relation has one shared set of application settings, not one per unit. |
| A counterpart's unit or application settings | Name the unit or application to read its committed settings, not its staged changes. On a peer relation, counterpart units are other units of the same application. |

A unit's current {ref}`member list <relation-scope>` selects counterparts for events; it is not an inventory of all readable settings. A settings read uses Juju's agents and controller, not a direct connection to the writing workload. If the charm sends a service address in its settings, reaching that service is a separate network operation.

(committing-relation-settings)=
### Committing relation settings

```{ibnote}
See also: {ref}`Juju CLI | Check relation communication <check-relation-communication>`
```

A successful hook or unit command submits its staged changes to the controller. A failed execution does not submit them; a failed commit does not publish them. The 16 MiB limit applies separately to each unit's and each application's complete set of settings on that relation. It counts the bytes in all keys and values, including settings unchanged by this write. Juju supplies the unit network keys `ingress-address` and `egress-subnets` and discards charm updates to them.

**Who can do this:** The unit agent submits changes on behalf of the unit, including application changes made by its leader.

(reading-relation-settings-after-departure)=
### Reading relation settings after departure

After a member leaves scope, Juju can return its archived unit settings if the live settings are gone. An empty or missing archive gives a not-found result. The {ref}`current member list <relation-scope>` describes participation separately from the archive. {ref}`Deleting the relation <data-removed-with-a-relation>` clears its archives.

(creating-a-relation-between-applications)=
(integrating-applications-to-create-a-relation)=
## Integrating applications to create a relation

```{ibnote}
See also: {ref}`Juju CLI | Integrate applications in the same model <integrate-applications-in-the-same-model>`
```

When a user integrates two applications, Juju records one {ref}`matched pair of endpoints <matching-relation-endpoints>` as a relation in the model. At least one application must be local. For a remote counterpart the other name identifies the {ref}`SAAS application <saas-application>` in this model.

The controller refuses a pair that already exists, including while it is being removed. It then checks that both applications, including any SAAS application, are alive. Container-scoped pairs must use compatible bases (same OS and channel track). A positive endpoint limit counts relations on that endpoint, not participating units. If an endpoint is at its limit, it cannot take another relation until one is removed.

A client can supply egress source networks when integrating applications across models. Juju rejects the same input for a same-model relation without leaving a partial pair. Success identifies the selected endpoints by application; it does not wait for {ref}`joining <joining-a-relation>` or return the model-local number.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>` on the model where the pair is added. The model must allow changes.

(cross-model-relation)=
(registering-a-relation-across-models)=
## Registering a relation across models

```{ibnote}
See also: {ref}`Juju CLI | Integrate applications across models <integrate-applications-across-models>`, [Terraform Provider for Juju | Integrate with an offer from a different controller](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-offers/#integrate-with-an-offer-from-a-different-controller)
```

```{ggarch}
:file: ../juju.ggarch
:view: Registering a cross-model relation
:caption: Publication makes endpoints available in the offering model. The consuming operator integrates the local and SAAS applications; Juju then registers the counterpart in the offering model. Each model assigns its own relation number.
:alt: Sequence from offer publication and consumption through creation of a relation in the consuming model and registration on the offering side.
```

A cross-model relation starts in the consuming model. When an operator integrates a local application with the {ref}`SAAS application <saas-application>` for an offer, Juju records the endpoint pair in that model. Either model can supply the provider or the requirer.

In the background, the consuming controller asks the offering controller to record the relation for the offered application. Each model gives the relation its own {ref}`number <relation-identity>`; both record the same UUID. The offering model creates an {ref}`offer connection <offer-connections>` with initial status `joining`. The offered application must still be alive for a new relation to register.

Each model represents the other side with stand-in records that Juju creates and removes itself; no unit agent runs for them. The consuming model knows the offered application by its {ref}`SAAS application name <saas-application-names>`. The offering model knows the consumer by an anonymised name beginning with `remote-`. Each side uses its local representation of the application with the received unit number.

For different controllers, the consuming controller must be able to reach an advertised API address of the offering controller. That connection is separate from network access between workloads.

**Who can do this:** Juju registers the counterpart on behalf of the consuming model after the local pair is added.

(listing-relations-in-a-model)=
## Listing relations in a model

```{ibnote}
See also: {ref}`Juju CLI | View all the current relations <view-all-the-current-relations>`, {ref}`Juju CLI | Get the relation ID <get-the-relation-id>`
```

The controller's model status includes each listed relation's local ID, key, endpoints, interface, scope and status. A client can omit fields, including the ID. A participating unit's details show its endpoint, relation ID and relation settings. In the offering model, status omits relations that connect consumers to an offer. The {ref}`offer connections <offer-connections>` show those consumers and the relation IDs assigned in the offering model.

**Who can do this:** A user with at least {ref}`model read access <user-access-model-read>` on the addressed model.

(suspending-and-resuming-a-relation)=
## Suspending and resuming a relation

```{ibnote}
See also: {ref}`Juju CLI | Suspend a cross-model relation <suspend-a-cross-model-relation>`, {ref}`Juju CLI | Resume a cross-model relation <resume-a-cross-model-relation>`
```

Suspension pauses participation in a cross-model relation while preserving the pair. The controller records the suspended flag and reason and sets status to `suspending`. Unit agents stop joining the relation and tear down their view; a leader can report `suspended` after the broken-hook step. Suspension can interrupt {ref}`access to a secret granted over the relation <relation-granted-secret-access>`.

Resumption allows the units to rejoin. The controller sets status to `joining` with an empty status message. A successful request does not mean that the units have finished leaving or rejoining. If the suspension followed a {ref}`loss of offer access <changing-access-to-an-offer>`, the user needs effective access again for the connection to work.

The request uses the addressed model's relation IDs. Juju refuses to suspend a same-model relation. A request for the current state succeeds without changing the reason; this check comes first, so resuming an unsuspended local relation has no effect. After the access and model-change checks, Juju processes the IDs in request order and records an outcome for each; a failure does not roll back changes to other relations. Even for a single ID, a status update can fail after the suspended flag changes.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>` on the addressed model. The model must allow changes.

(removing-a-relation)=
## Removing a relation

Removal ends a relation; {ref}`suspension <suspending-and-resuming-a-relation>` preserves a cross-model pair for later use.

(requesting-relation-removal)=
### Requesting relation removal

```{ibnote}
See also: {ref}`Juju CLI | Remove a relation <remove-a-relation>`, [Terraform Provider for Juju | Remove a relation](https://canonical.com/juju/docs/terraform-provider-juju/latest/howto/manage-relations/#remove-a-relation)
```

The controller selects an existing relation by its model-local ID or by two application names, optionally qualified by endpoint. If several relations match, qualify one or both names until they identify a single pair, or use its ID. Juju does not run the matching rules for creating a new pair. It refuses to remove a peer relation directly; the peer is removed with its application.

Ordinary removal changes a live relation to dying and schedules cleanup. The controller can schedule a dying relation again. Success acknowledges the request; the {ref}`departure gates <waiting-for-relation-members-to-leave>` determine when it disappears. A positive wait on a forced request schedules an ordinary attempt immediately and a forced job after the wait. With no positive wait, the forced job is scheduled immediately. A nonforced request ignores the delay.

**Who can do this:** A user with at least {ref}`model write access <user-access-model-write>` on the addressed model. The model must allow removals.

(waiting-for-relation-members-to-leave)=
### Waiting for relation members to leave

```{ibnote}
See also: {ref}`Juju CLI | Remove a relation <remove-a-relation>`
```

Ordinary cleanup gives units time to depart. The deletion gate depends on where the relation lives:

| Relation being removed | When ordinary cleanup can delete it |
|---|---|
| Same-model | After all units leave. If exactly one remains, Juju can depart it when it is no longer alive and its workload status is `error` or `blocked`. |
| Cross-model, consuming side | Juju departs the offered application's stand-in units as it marks the relation dying. Ordinary cleanup waits for every remaining unit to leave. |
| Cross-model, offering side | Juju departs the consumer's stand-in units and retries any remaining stand-in departures before checking the other units. Ordinary cleanup waits for every remaining unit to leave. |

Removal in one model also asks the other model, in the background, to remove its side. These are ordinarily separate removal jobs, so the two models can finish at different times. If the consuming controller finds the relation already gone locally, it can ask the offering controller to force cleanup after one minute.

Forcing removal can clear remaining membership without waiting for normal departure. A workload can lose its opportunity to clean up the connection.

(data-removed-with-a-relation)=
### Data removed with a relation

```{ibnote}
See also: {ref}`Juju CLI | Remove a relation <remove-a-relation>`
```

Deleting the relation clears its application settings, archived unit settings and relation-scoped secret grants. Removing a grant does not delete the secret. When a SAAS application in the consuming model has no remaining relations, Juju removes that application's stand-in units but keeps the SAAS application for reuse. Removing one connection does not withdraw the offer or remove either deployed application. {ref}`Removing the SAAS application <removing-a-saas-application>` or {ref}`withdrawing the offer <removing-an-offer>` affects a different set of connections.
