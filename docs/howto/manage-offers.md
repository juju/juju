---
myst:
  html_meta:
    description: "Learn to create and manage offers in Juju, enabling application integration across different models, controllers, and clouds."
---

(manage-offers)=
# How to manage offers

```{ibnote}
See also: {ref}`offer`
```

The examples use a source application in the machine model `model-offer` and a sink application in a separate machine model.

(manage-an-offer-on-the-offering-side)=
## Manage an offer on the offering side

(create-an-offer)=
### Create an offer

```{ibnote}
See also: {ref}`Creating an offer <creating-an-offer>`, {ref}`Offer URLs <offer-urls>`
```

To create an offer, give `juju offer` the application and endpoint as `application:endpoint`. You can also give the offer a name. For example, in `model-offer`, deploy the Juju QA source charm and offer its `sink` endpoint as `dummy-offer`:

```text
juju deploy juju-qa-dummy-source --base ubuntu@22.04
juju offer dummy-source:sink dummy-offer
```

To offer several endpoints of one application, separate the endpoint names with commas: `application:endpoint1,endpoint2`.

To find an application's endpoints, run the `show-application` command followed by the application, and check the list under `endpoint-bindings`:

```text
juju show-application dummy-source
dummy-source:
  charm: juju-qa-dummy-source
  ...
  endpoint-bindings:
    "": alpha
    sink: alpha
    ...
```

```{ibnote}
See more: {ref}`command-juju-offer`
```

(view-an-offers-details)=
### View an offer’s details

```{ibnote}
See also: {ref}`Viewing an offer <viewing-an-offer>`
```

To view the details of an offer, run the `show-offer` command followed by the offer URL. For example:

```text
juju show-offer admin/model-offer.dummy-offer
Store  URL                           Access  Description                                                   Endpoint  Interface    Role
prod   admin/model-offer.dummy-offer  admin   This dummy charm is used to verify that a relationship ...  sink      dummy-token  requirer
```

To see the full description and the access entries visible to you, add `--format yaml`:

```text
juju show-offer admin/model-offer.dummy-offer --format yaml
prod:admin/model-offer.dummy-offer:
  description: |
    This dummy charm is used to verify that a relationship is created correctly
  access: admin
  endpoints:
    sink:
      interface: dummy-token
      role: requirer
  users:
    admin:
      display-name: admin
      access: admin
```

```{ibnote}
See more: {ref}`command-juju-show-offer`
```

(control-access-to-an-offer)=
### Control access to an offer

```{ibnote}
See also: {ref}`Changing access to an offer <changing-access-to-an-offer>`
```

**Grant access.** To grant a user access to an offer, run the `grant` command followed by the user, the access level and the offer URL. For example, to grant `bob` `consume` access:

```text
juju grant bob consume admin/model-offer.dummy-offer
```

**Revoke access.** To revoke a user's access to an offer:

1. Check the user's connections to the offer, because {ref}`revoking access <changing-access-to-an-offer>` can suspend their relations:

   ```text
   juju offers dummy-offer
   ```

2. Run the `revoke` command followed by the user, the access level and the offer URL. For example, to revoke `bob`'s `consume` access:

   ```text
   juju revoke bob consume admin/model-offer.dummy-offer
   ```

   To remove `bob`'s explicit grant on the offer, revoke `read`:

   ```text
   juju revoke bob read admin/model-offer.dummy-offer
   ```

```{note}
Revoking `read` from a named user does not hide the offer from everyone: every offer also grants `read` to `everyone@external` (every externally authenticated user), and a user with model `read` on the offering model sees every offer in it regardless of their offer access. See {ref}`offer access <offer-access>`.
```

```{ibnote}
See more: {ref}`command-juju-grant`, {ref}`command-juju-revoke`
```

(inspect-relations-to-an-offer)=
### Inspect relations to an offer

```{ibnote}
See also: {ref}`Listing offers and their connections <listing-offers-and-their-connections>`
```

To view the connections to offers in the current model, run `juju offers`. To find a connection made by a particular user, look in the `User` column. For example, to inspect connections to `dummy-offer`:

```text
juju offers dummy-offer
Offer        User   Relation ID  Status  Endpoint  Interface    Role      Ingress subnets
dummy-offer  admin  2            joined  sink      dummy-token  requirer  198.51.100.0/24
```

To see how many connections are joined out of the total for each offer, add `--format summary`. To see the UUID of the consuming model for a connection, use `--format yaml`.

```text
juju offers --format summary
```

To list the offers of one application, use `--application`:

```text
juju offers --application dummy-source
```

To see which offers grant a user `consume` or `admin` access, use `--allowed-consumer` with `--format summary`:

```text
juju offers --format summary --allowed-consumer mary
```

```{ibnote}
See more: {ref}`command-juju-offers`
```

(suspend-resume-or-remove-a-relation-to-an-offer)=
### Suspend, resume, or remove a relation to an offer

**Find the relation ID.** Several applications can relate to the same offer, so you identify a relation by its ID. Run `juju offers` for the offer and read the `Relation ID` column:

```text
juju offers dummy-offer
```

**Suspend a relation.** To suspend a relation, run the `suspend-relation` command followed by the relation ID and, optionally, a message. For example:

```text
juju suspend-relation 2 --message "reason for suspension"
```

```{note}
Suspended relations will run the relation departed / broken hooks on either end, and any firewall ingress will be closed.
```

**Resume a relation.** To resume a suspended relation, run the `resume-relation` command followed by the relation ID:

```text
juju resume-relation 2
```

The `suspend-relation` and `resume-relation` commands also take several relation IDs, separated by spaces:

```text
juju suspend-relation 3 4 5 --message "reason for suspension"
```

**Remove a relation.** To remove a relation, run the `remove-relation` command followed by the relation ID:

```text
juju remove-relation 2
```

```{note}
Removing a single relation on either side removes that relation on the other side. To remove **all** of a SAAS application's relations from the consuming side, {ref}`remove the SAAS application <remove-a-saas-application>`.
```

```{ibnote}
See more: {ref}`command-juju-suspend-relation`, {ref}`command-juju-resume-relation`, {ref}`command-juju-remove-relation`
```

(limit-ingress-on-the-offering-side)=
### Limit ingress on the offering side

To limit the ingress that consumers can request, set {ref}`model-config-saas-ingress-allow` on the offering model. Changing this setting requires at least {ref}`model write access <user-access-model-write>` on that model.

```text
juju model-config saas-ingress-allow=103.37.0.0/16
```

Juju rejects a request for ingress outside the configured ranges. It checks the allowlist when a consuming model publishes its requested networks, including when those networks change for an existing relation.

To read the current setting:

```text
juju model-config saas-ingress-allow
```

```{note}
For a machine application that is not exposed, Juju uses the configured allowlist for cross-model relation firewall rules if more than 20 requested CIDRs remain after merging ranges.
```

```{ibnote}
See more: {ref}`command-juju-model-config`
```

(remove-an-offer)=
### Remove an offer

```{ibnote}
See also: {ref}`Removing an offer <removing-an-offer>`
```

To remove an offer:

1. Check whether the offer has connections:

   ```text
   juju offers --format summary dummy-offer
   ```

2. If the offer has connections, {ref}`remove each relation to the offer <suspend-resume-or-remove-a-relation-to-an-offer>`, and check again until it has none. Alternatively, skip this step and add `--force` to the `remove-offer` command below: it also removes the offer's connections and the relations to the offer in the offering model, but a consuming model keeps its SAAS application and relations until its controller detects the offer is gone.

3. Run the `remove-offer` command followed by the offer URL:

   ```text
   juju remove-offer admin/model-offer.dummy-offer
   ```

4. If another model consumed the offer, watch that consuming model. For example, for the `frontend` model on the `production` controller:

   ```text
   watch -n 1 juju status -m production:frontend
   ```

   When the offer's SAAS application disappears from the SAAS section, press {kbd}`Ctrl`+{kbd}`C` to stop watching.

```{ibnote}
See more: {ref}`command-juju-remove-offer`
```

(use-an-offer-on-the-consuming-side)=
## Use an offer on the consuming side

(find-an-offer-to-use)=
### Find an offer to use

```{ibnote}
See also: {ref}`Finding offers <finding-offers>`
```

To find offers you can see on the current controller, run `juju find-offers`. To search another controller, give its name followed by a colon:

```text
juju find-offers prod:
Store  URL                           Access  Interfaces
prod   admin/model-offer.dummy-offer  admin   dummy-token:sink
```

To see the access entries visible to you for each offer, add `--format yaml`:

```text
juju find-offers --offer dummy-offer --format yaml
prod:admin/model-offer.dummy-offer:
  access: admin
  endpoints:
    sink:
      interface: dummy-token
      role: requirer
  users:
    admin:
      display-name: admin
      access: admin
    bob:
      access: read
```

To find the offers in a model, give the model, with or without a controller:

```text
juju find-offers admin/another-model
juju find-offers prod:admin/another-model
```

To find the offers with an interface, on the current controller or on another one, add `--interface`:

```text
juju find-offers --interface dummy-token
juju find-offers --interface dummy-token prod:
```

To find offers with `dummy` in their name, add `--offer`:

```text
juju find-offers --offer dummy
```

```{ibnote}
See more: {ref}`command-juju-find-offers`
```

(consume-an-offer)=
### Consume an offer

```{ibnote}
See also: {ref}`Consuming an offer <consuming-an-offer>`, {ref}`SAAS application names <saas-application-names>`
```

To consume an offer, run the `consume` command followed by the offer URL. This creates a SAAS application for the offer in your model. For example:

```text
juju consume admin/model-offer.dummy-offer
Added admin/model-offer.dummy-offer as dummy-offer
```

If the offer's name is already in use in your model, choose a different local name when you consume the offer:

```text
juju consume admin/model-offer.dummy-offer renamed-offer
```

If the offer is on another controller, put the controller name and a colon in front of the offer URL:

```text
juju consume prod:admin/model-offer.dummy-offer
```

To check which offers the consuming model has consumed, run `juju status`. In the SAAS section, match the offering controller (`Store`) and offer URL to the local name (`SAAS`). Use that name to {ref}`inspect the SAAS application <inspect-a-saas-application>`.

```text
juju status
...
SAAS         Status  Store  URL
dummy-offer  active  prod   admin/model-offer.dummy-offer
...
```

```{ibnote}
See more: {ref}`command-juju-consume`, {ref}`command-juju-status`
```

(integrate-with-an-offer)=
### Integrate with an offer

```{ibnote}
See also: {ref}`Consuming an offer <consuming-an-offer>`, {ref}`Cross-model relation <cross-model-relation>`
```

To integrate an application in your model with an offer, run `juju integrate` with the application and the offer URL. For example, in a different machine model from the one offering `dummy-offer`, deploy the Juju QA sink charm and integrate it with the offer:

```text
juju deploy juju-qa-dummy-sink --base ubuntu@22.04
juju integrate dummy-sink:source admin/model-offer.dummy-offer
```

Given an offer URL, `integrate` first consumes the offer and then adds the relation. If the relation then fails, the SAAS application stays in your model: integrate with it again, or {ref}`remove it <remove-a-saas-application>`.

If you consumed the offer under another name, integrate with that name, not with the offer URL:

```text
juju integrate dummy-sink:source renamed-offer
```

To select a particular offered endpoint, consume the offer first, then append the endpoint to the local SAAS application name. An offer URL passed directly to `juju integrate` cannot include an endpoint:

```text
juju integrate dummy-sink:source renamed-offer:sink
```

```{ibnote}
See more: {ref}`command-juju-integrate`
```

(set-egress-subnets-on-the-consuming-side)=
### Set egress subnets on the consuming side

When the consuming model is behind NAT, its traffic leaves the network from a translated address or network. To have the offering side open its firewall to that traffic, run the `integrate` command with `--via`, followed by the translated subnets in CIDR notation, separated by commas (a single address is a `/32`). For example:

```text
juju integrate dummy-sink:source prod:admin/model-offer.dummy-offer --via 198.51.100.0/24
```

To use the same subnets for every cross-model relation of the consuming model, set the `egress-subnets` model configuration key in the consuming model instead:

```text
juju model-config egress-subnets=198.51.100.0/24
```

```{ibnote}
See more: {ref}`command-juju-integrate`, {ref}`command-juju-model-config`
```

To limit the ingress that consumers can request instead, {ref}`limit ingress on the offering side <limit-ingress-on-the-offering-side>`.
