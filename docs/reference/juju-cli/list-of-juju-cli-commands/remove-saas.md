(command-juju-remove-saas)=
# `juju remove-saas`
> See also: [consume](#command-juju-consume), [offer](#command-juju-offer)

## Summary
Remove SAAS applications and their relations from the consuming model.

## Usage
```text
juju remove-saas [options] <saas-application-name> [<saas-application-name>...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--force` | false | Force the removal of the SAAS applications' relations |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-wait` | false | Do not wait for forced relation removal to complete; requires --force |

## Examples

Remove the SAAS application `hosted-mysql` and its relations from the current model:

    juju remove-saas hosted-mysql

Remove the SAAS applications `hosted-mysql` and `orders-db` and their relations from model `frontend`:

    juju remove-saas -m frontend hosted-mysql orders-db


## Details
Give the local names shown in the SAAS section of `juju status`, not
the offer URLs. Removing a SAAS application terminates any relations it has,
which may leave related local applications in a non-functional state. A name
that does not match a SAAS application in the model is skipped without an
error, so check the SAAS section of `juju status` to confirm removal.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/saas-application/