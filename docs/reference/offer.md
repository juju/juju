---
myst:
  html_meta:
    description: "Juju offer reference: what an offer is, its URL, access and connections, and what the controller accepts and refuses when offers are created, viewed, shared, listed, removed, found and consumed."
---

(offer)=
# Offer

```{ibnote}
See also: {ref}`Juju CLI | Manage offers <manage-offers>`, {ref}`Terraform Provider for Juju | Manage offers <tfjuju:manage-offers>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Offer across models
:caption: An offer lets applications in other models use only the endpoints you choose to share. Here the offering model shares endpoints A and B of one application. In the consuming model, an application integrates with the SAAS application for that offer. That relation counts as one connection to the offer. Endpoint C is not accessible through it.
:alt: The offering model contains an application with endpoints A, B and C. Only A and B have arrows to the offer. An arrow labelled “consumed as” leads from the offer to a SAAS application in the consuming model. A second arrow connects the SAAS application to an application in that model.
```

In Juju, an **offer** is a set of {ref}`endpoints <application-endpoint>` that one {ref}`application <application>` shares outside its {ref}`model <model>` (the offering model). Applications in other models can use those endpoints to form a {ref}`cross-model relation <cross-model-relation>`. A {ref}`user <user>` can {ref}`consume the offer <consuming-an-offer>` in another model (the consuming model). Juju creates one {ref}`SAAS application <saas-application>` for the offer the first time it is consumed in that model. Each relation to that SAAS application counts as one {ref}`connection <offer-connections>` to the offer.

Users of the offering model's {ref}`controller <controller>` can hold {ref}`offer access <offer-access>` separately from their model access. Only a {ref}`model admin <user-access-model-admin>` on the offering model or a {ref}`controller superuser <user-access-controller-superuser>` on its controller can {ref}`create <creating-an-offer>` or {ref}`remove <removing-an-offer>` offers. Either can {ref}`grant offer access <changing-access-to-an-offer>`, as can an {ref}`offer admin <user-access-offer-admin>`. A user with {ref}`model read access <user-access-model-read>` on the offering model can {ref}`find every offer <finding-offers>` in it; a model admin there can also {ref}`list its offers' connections <listing-offers-and-their-connections>`.

(offer-urls)=
## Offer URLs

An offer URL has the form `<qualifier>/<model>.<offer>`. The qualifier and model name identify the offering model. Juju sets the qualifier when it creates the model. The offer name identifies the offer in that model. A client that works with several controllers may let a user put a controller name and a colon in front of the URL to choose the controller it sends the request to (for example, `prod:alice/default.hosted-mysql`); the controller name is not part of the offer's URL.

(offer-access)=
## Offer access

A user's access to an offer is one of three levels, in increasing order: {ref}`read <user-access-offer-read>`, {ref}`consume <user-access-offer-consume>` and {ref}`admin <user-access-offer-admin>`. The offering controller holds offer access separately from model access, and some access levels on the offering model and the offering controller also allow offer operations.

Every offer has an owner: the user who created it, or another user that they named as the owner when they {ref}`created it <creating-an-offer>`. When the offering controller creates an offer, it grants the owner `admin` on the offer, and grants `read` to the user `everyone@external`. The `everyone@external` user stands for every user authenticated by an external identity provider, so this `read` grant reaches only those users. Any other user, including every local user, has only the offer access that a user grants them by name.

A user's access also decides which offers they see when they view or find offers, and whose access each offer lists:

- A user with {ref}`model admin access <user-access-model-admin>` on the offering model, or with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller, sees every offer in the offering model and the access of every user to each.
- A user with at least {ref}`model read access <user-access-model-read>` on the offering model sees every offer in it, whatever their access to the offer, and only their own offer access.
- Any other user sees only the offers on which they have at least {ref}`offer read access <user-access-offer-read>`, and only their own offer access.

No list of users includes the `everyone@external` grant.

(user-access-offer-read)=
### Offer `read` access

A user with `read` may {ref}`find <finding-offers>` and {ref}`view <viewing-an-offer>` the offer.

(user-access-offer-consume)=
### Offer `consume` access

A user with `consume` may also obtain the offering controller's connection details to {ref}`consume the offer <consuming-an-offer>`. Adding the offered application to the consuming model also requires at least {ref}`model write access <user-access-model-write>` on that model.

(user-access-offer-admin)=
### Offer `admin` access

An offer administrator can also {ref}`change other users' access to this offer <changing-access-to-an-offer>`.

(offer-connections)=
## Offer connections

An offer's connections are the relations that applications in consuming models have with it, one connection for each relation. A connection records the consuming model, the user who made the relation, the endpoint, the relation and its status. Its ingress subnets are the source networks that the consuming side reports for traffic to the offering side over that relation.

While any connection remains, even a suspended one, ordinary removal of the offer is blocked. To remove the offer without forcing removal, first remove the relations to it.

(managing-an-offer-on-the-offering-side)=
## Managing an offer on the offering side

(creating-an-offer)=
### Creating an offer

```{ibnote}
See also: {ref}`Juju CLI | Create an offer <create-an-offer>`, [Terraform Provider for Juju | Create an offer](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-offers/#create-an-offer)
```

Creating an offer shares endpoints of an application in the offering model with other models. A user gives the application and at least one of its endpoints, and may give the offer a name; an offer without a name is named after the application. Every endpoint must have global scope. The offering controller refuses an endpoint with container scope, which a subordinate application uses to attach to its principal.

The user who creates the offer owns it, unless they name another existing user as the owner. That user must also have model `admin` on the offering model or controller `superuser` on the offering controller.

An offer cannot be updated. If the offering model already has an offer with the requested name, the offering controller compares the two by application and endpoints. If they match, the request succeeds and changes nothing, even if other details, such as the owner, differ; if they do not, the offering controller refuses the request. To change an offer, a user removes it and creates it again.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>` on the offering model, or with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller.

(viewing-an-offer)=
### Viewing an offer

```{ibnote}
See also: {ref}`Juju CLI | View an offer’s details <view-an-offers-details>`, [Terraform Provider for Juju | Look up an offer by URL](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-offers/#reference-an-externally-managed-offer)
```

Viewing an offer by its exact {ref}`URL <offer-urls>` (without an endpoint) returns its description, offered endpoints and the access entries visible to the caller. Each endpoint has a name, interface and role. The {ref}`offer visibility rules <offer-access>` determine which access entries the caller sees.

The offering controller returns the offer's own description if it has one. Otherwise it returns the description from the offered application's charm metadata.

**Who can do this:** A user with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller, at least {ref}`model read access <user-access-model-read>` on the offering model, or at least {ref}`offer read access <user-access-offer-read>` on this offer.

(changing-access-to-an-offer)=
### Changing access to an offer

```{ibnote}
See also: {ref}`Juju CLI | Control access to an offer <control-access-to-an-offer>`, {ref}`Terraform Provider for Juju | Manage access to an offer <tfjuju:manage-access-to-an-offer>`
```

Changing access to an offer grants a user an offer access level or revokes one. A user gives the other user's name, the level and the offer URL. The offer must exist, and the other user must exist and be enabled on the offering controller. Granting a level the user already holds or a lower level is refused; revoke access instead to lower it.

If a user relies on an offer grant to consume the offer, revoking `consume` or `read` takes away that ability. Before lowering the user's access, the offering controller suspends each of their relations to the offer with the message `offer access revoked`. If the user can still consume the offer as a model `admin` on the offering model or a controller `superuser` on the offering controller, their relations stay as they are. Granting access again does not resume a suspended relation; each one stays suspended until a user resumes it.

**Who can do this:** A user with {ref}`offer admin access <user-access-offer-admin>` on the offer, with {ref}`model admin access <user-access-model-admin>` on the offering model, or with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller.

(listing-offers-and-their-connections)=
### Listing offers and their connections

```{ibnote}
See also: {ref}`Juju CLI | Inspect relations to an offer <inspect-relations-to-an-offer>`, [Terraform Provider for Juju | Query offers in a model](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-models/#define-what-you-want-to-query-for)
```

Listing offers shows the offers of one or more offering models with their {ref}`connections <offer-connections>`. A user gives one or more filters, and each filter must name an offering model; the list covers the models that the filters name.

An offer name matches names containing that text, and an application name must match exactly; when both are given, the offer must match both. An interface match instead adds any offer with a matching endpoint, independent of the name and application filters, the same way a user's explicit `consume` or `admin` grant adds any offer they can access, even one that fails the other filters. On a 4.1 controller, specifying a connected user does not restrict the results.

If no offer in the selected models matches, the list is empty. To look up one known offer instead, {ref}`view it by URL <viewing-an-offer>`.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>` on each offering model that the filters name, or with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller. Access to individual offers alone is not enough.

(removing-an-offer)=
### Removing an offer

```{ibnote}
See also: {ref}`Juju CLI | Remove an offer <remove-an-offer>`, [Terraform Provider for Juju | Remove an offer](https://documentation.ubuntu.com/terraform-provider-juju/latest/howto/manage-offers/#remove-an-offer)
```

```{ggarch}
:file: ../juju.ggarch
:view: Offer removal
:caption: Removing an offer deletes it from the offering model before the consuming model finishes cleanup. Here an admin has already removed the offer's relations. The consuming model still has the SAAS application until its controller learns that the offer is gone and removes the application. One controller can manage both models.
:alt: A sequence with four lifelines: Offering model's admin, Client, Offering model's controller and Consuming model's controller. The admin runs juju remove-offer; the client asks the offering model's controller to remove the offer; that controller deletes the offer and returns "removed"; the client returns "done" to the admin. Only after that, a watcher tells the consuming model's controller that the offer is terminated, and it removes the SAAS application.
```

Removing an offer deletes an existing offer from the offering model at once. A user gives the offer URL and may ask for a forced removal. Ordinary removal is refused while the offer still has {ref}`connections <offer-connections>`; forced removal also removes those connections and the relations to the offer in the offering model. A consuming model keeps both its SAAS application and that application's relations until its controller detects that the offer is gone and {ref}`removes them <removing-a-saas-application>`. A consuming model can therefore still show the SAAS application after a successful removal.

If a request names several offers, the offering controller reports success or failure for each. Failure to remove one does not undo the removal of another.

When the offering controller deletes an application, it also deletes the application's offers.

**Who can do this:** A user with {ref}`model admin access <user-access-model-admin>` on the offering model, or with {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller. Offer access alone is not enough.

(using-an-offer-on-the-consuming-side)=
## Using an offer on the consuming side

(finding-offers)=
### Finding offers

```{ibnote}
See also: {ref}`Juju CLI | Find an offer to use <find-an-offer-to-use>`
```

Finding offers shows {ref}`visible offers <offer-access>` that match a filter on their offering model, name, application or endpoints. A single filter can omit the offering model to search across models on the controller that receives the request. When a request gives more than one filter, every filter must name an offering model.

A search across models uses only one of any models that share a name under different qualifiers. To search all of them, send a separate request for each model, specifying its qualifier and name.

Within the models searched, an offer name matches names containing that text. A search with both a name and an interface returns any offer matching either one, not only offers matching both.

If no visible offer matches, the result is empty. A matching offer's {ref}`URL <offer-urls>` identifies it for {ref}`viewing its details <viewing-an-offer>`.

**Who can do this:** Any user who can log in to the controller that receives the request; which offers appear depends on the access described above.

(consuming-an-offer)=
### Consuming an offer

```{ibnote}
See also: {ref}`Juju CLI | Consume an offer <consume-an-offer>`, {ref}`Juju CLI | Integrate with an offer <integrate-with-an-offer>`, {ref}`Terraform Provider for Juju | Integrate with an offer <tfjuju:integrate-with-an-offer>`
```

```{ggarch}
:file: ../juju.ggarch
:view: Consuming an offer
:caption: The offering model's controller authorizes access to the offer. On first use, the consuming model's controller creates the SAAS application in that model. The same controller can serve both models.
:alt: A user runs juju consume. The client gets the offer details and permission from the offering model's controller, then passes them to the consuming model's controller. That controller creates a SAAS application with status unknown and returns success to the client.
```

When a user consumes an offer, the offering model's controller first authorizes access to the offer. On first use in the consuming model, provided changes are not blocked in that model (having model `write` does not bypass a block), the consuming model's controller creates a {ref}`SAAS application <saas-application>` with the offer's endpoints and a valid, unused {ref}`local name <saas-application-names>`. If the models are on different controllers, the consuming model's controller also records how to reach the offering model's controller. Applications in the consuming model can then integrate with the SAAS application in a {ref}`cross-model relation <cross-model-relation>`.

If the consuming model already has a SAAS application for the offer, consuming it again succeeds without creating another application or changing the existing name. This also applies while the existing SAAS application is being removed.

**Who can do this:** The user needs access on **both** sides:

- On the offering side: at least {ref}`offer consume access <user-access-offer-consume>` on the offer, {ref}`model admin access <user-access-model-admin>` on the offering model, or {ref}`controller superuser access <user-access-controller-superuser>` on the offering controller. Model `read` or `write` on the offering model alone is not enough.
- On the consuming side: at least {ref}`model write access <user-access-model-write>` on the consuming model.
