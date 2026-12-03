(command-juju-offer)=
# `juju offer`
> See also: [consume](#command-juju-consume), [integrate](#command-juju-integrate), [remove-saas](#command-juju-remove-saas)

## Summary
Offer application endpoints for use in other models.

## Usage
```text
juju offer [options] [[<dot-free-model-qualifier>/]<model-name>.]<application-name>:<endpoint-name>[,<endpoint-name>...] [<offer-name>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |

## Examples

    juju offer mysql:db
    juju offer mymodel.mysql:db
    juju offer db2:db hosted-db2
    juju offer db2:db,log hosted-db2


## Details

Deployed application endpoints are offered for use by consumers.
By default, the offer is named after the application, unless
an offer name is explicitly specified.

Without a model prefix, Juju uses the current model on the controller
selected with `-c` (this command does not accept `-m`).

If the model's qualifier contains a dot, switch to that model first and
give the application and endpoints without a model prefix.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/