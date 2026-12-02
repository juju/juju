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
    juju find-offers --interface mysql
    juju find-offers --url staging/mymodel.db2
    juju find-offers --offer db2



## Details

Find offered application endpoints visible to the current user. Finding an
offer does not by itself mean you have permission to consume it.

Without a URL term, the search covers all models on the selected controller:
`-m` picks the controller through its model, but does not limit the search
to that model. Use `<controller>:` in the URL term to search another
controller, or include a model there to limit the search to that model.

Use `--offer` without a URL term to match offer names containing that text.
With a positional URL term, its offer-name component replaces `--offer`,
even when that component is empty. Combining a name term or `--offer` with
`--interface` returns offers matching either filter, not only offers
matching both.

The table lists interfaces as `interface:endpoint` pairs. If nothing
matches, the command returns an error.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/