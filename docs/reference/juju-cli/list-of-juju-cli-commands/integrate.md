(command-juju-integrate)=
# `juju integrate`
> See also: [consume](#command-juju-consume), [find-offers](#command-juju-find-offers), [set-firewall-rule](#command-juju-set-firewall-rule), [suspend-relation](#command-juju-suspend-relation)

**Aliases:** relate

## Summary
Integrate two applications.

## Usage
```text
juju integrate [options] <application>[:<endpoint>] <application>[:<endpoint>] | <application>[:<endpoint>] <offer-url>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--via` |  | For cross model relations, specify the egress subnets for outbound traffic |

## Examples

Integrate two applications with a single compatible pair:

    juju integrate wordpress mysql

Select the MediaWiki endpoint when that resolves the pair:

    juju integrate mediawiki:db mysql

Integrate a local etcd application with an EasyRSA Certificate Authority
offered from the `secrets` model:

    juju integrate etcd secrets.easyrsa

Supply the source networks seen by the provider for a database offer:

    juju integrate wordpress automation/prod.mysql --via 192.168.0.0/16,10.0.0.0/8


## Details

Integrate two applications through compatible endpoints to create a relation.
This command does not test whether the workloads can reach each other.

### Integrating applications in the same model

Give two deployed application names in either order. If Juju reports
ambiguity, use `application:endpoint` to select one of the reported pairs.
Use endpoint names, not interface names. Qualify either or both applications.

Do not use `integrate` for a peer relation; Juju creates it when deploying
the application.

### Cross-model relations

In the consuming model, integrate a local application with the local name of a
consumed offer. Qualify that name to select one of the offered endpoints.

Alternatively, give one offer URL of the form
`[controller:][qualifier/]model.offer` without an endpoint suffix. The
command consumes the offer first, so a local SAAS application can remain even
if Juju fails to create the relation. If you already consumed the offer under
an alias, use that alias instead of the URL.

### Cross-model relations: network management

Use `--via` to supply a comma-separated list of egress source CIDRs for a
cross-model relation. For an offered provider endpoint, use the source network
the provider sees after any address translation.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/