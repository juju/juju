(command-juju-remove-offer)=
# `juju remove-offer`
> See also: [find-offers](#command-juju-find-offers), [offer](#command-juju-offer)

## Summary
Remove one or more offers.

## Usage
```text
juju remove-offer [options] <offer-name-or-url> [<offer-name-or-url>...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--force` | false | Remove the offer as well as any relations to the offer |
| `-y`, `--yes` | false | Skip the confirmation prompt for forced removal |

## Examples

    juju remove-offer staging/mymodel.hosted-mysql
    juju remove-offer staging/mymodel.hosted-mysql --force
    juju remove-offer hosted-mysql


## Details

Remove one or more application offers.

Without `--force`, removal fails if an offer still has connections and
does not prompt for confirmation. If the `--force` option is specified, any
existing relations to the offer will also be removed after a confirmation
prompt (skipped with `-y` or `--yes`).

Offers to remove are normally specified by their URL (without an endpoint).
It's also possible to specify just the offer name, in which case the offer
is considered to reside in the current model on the controller selected with
`-c` (this command does not accept `-m`). All offers in one command must
use the same controller.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/