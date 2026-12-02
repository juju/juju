(command-juju-offers)=
# `juju offers`
> See also: [find-offers](#command-juju-find-offers), [show-offer](#command-juju-show-offer)

**Aliases:** list-offers

## Summary
Lists shared endpoints.

## Usage
```text
juju offers [options] [<offer-name>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--active-only` | false | Only return results with at least one connection, even if none are joined |
| `--allowed-consumer` |  | Return results where the user has a consume or admin grant on the offer |
| `--application` |  | Return results matching the application |
| `--connected-user` |  | Currently has no effect; see the User column instead |
| `--format` | tabular | Specify output format (json&#x7c;summary&#x7c;tabular&#x7c;yaml) |
| `--interface` |  | Return results matching the interface name |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |

## Examples

    juju offers
    juju offers -m model
    juju offers --interface db2
    juju offers --application mysql
    juju offers --allowed-consumer mary
    juju offers hosted-mysql
    juju offers hosted-mysql --active-only


## Details

List information about applications' endpoints that have been shared and who is connected.

The default tabular output shows each user connected (relating to) the offer, and the
relation id of the relation.

The summary output shows one row per offered endpoint, with the offer's
joined/total connection count on its first row.

The YAML output shows additional information about the source of connections, including
the source model UUID.

The optional `<offer-name>` matches offer names containing that text, while
`--application` matches the application name exactly; when both are given,
an offer must match both. `--interface` instead adds any offer with a
matching endpoint, and `--allowed-consumer` adds any offer on which the user
has a `consume` or `admin` grant, independent of the name and
`--application` filters. `--active-only` restricts the result to offers
with at least one connection, even if none are joined. `--connected-user`
currently has no effect.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/