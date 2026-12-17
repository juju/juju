(command-juju-find-offers)=
# `juju find-offers`
> See also: [show-offer](#command-juju-show-offer)

## Summary
Find offered application endpoints.

## Usage
```text
juju find-offers [options] [<offer-url-term>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `--interface` |  | Return results matching the interface name |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--offer` |  | Return results matching offer names containing this text |
| `--url` |  | Return results matching the offer URL; cannot be combined with --offer |

## Examples

    juju find-offers
    juju find-offers mycontroller:
    juju find-offers staging/mymodel
    juju find-offers mycontroller:staging/mymodel
    juju find-offers --interface mysql
    juju find-offers --url staging/mymodel.db2
    juju find-offers --offer db2



## Details

Find offered application endpoints visible to the current user. Finding an
offer does not by itself mean you have permission to consume it.

Without a model in the URL term, the search is controller-wide. The
`-m` option selects a controller through a model but does not limit
the search to that model. Use `<controller>:` to search another
controller. To search one model, give `<qualifier>/<model>`, with the
controller prefix if the model is on another controller.

A controller-wide search can omit models that share a name under different
qualifiers. To search each of those models, give its qualifier and name in
a separate invocation.

Use `--offer` without a URL term to match offer names containing that text.
With a positional URL term, its offer-name component replaces `--offer`,
even when that component is empty. Combining a name term or `--offer` with
`--interface` returns offers matching either filter, not only offers
matching both.

The table lists interfaces as `interface:endpoint` pairs. If nothing
matches, the command returns an error.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/