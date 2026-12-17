(command-juju-show-offer)=
# `juju show-offer`
> See also: [find-offers](#command-juju-find-offers)

## Summary
Show an offer's endpoints, description and access.

## Usage
```text
juju show-offer [options] [<controller>:]<offer-url> | <offer-name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |

## Examples

To show extended information for the offer `prod` in the model `default`
on the selected Juju controller:

    juju show-offer default.prod

To show information for the offer `prod` in the model `staging/default`:

    juju show-offer staging/default.prod

To show information for the offer `prod` in the model `staging/default` on an
accessible controller named `controller`:

    juju show-offer controller:staging/default.prod


## Details

Give an offer URL without an endpoint, or just the offer name for an offer
in the selected model. The table shows the offer's description, access
and endpoints. Use YAML or JSON for the full description and the user
access entries visible to you.

Include the model qualifier in an offer URL on another controller. If you
omit it, Juju uses the username on the controller selected by `-m`
or the current model.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/