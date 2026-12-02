(command-juju-remove-saas)=
# `juju remove-saas`
> See also: [consume](#command-juju-consume), [offer](#command-juju-offer)

## Summary
Remove consumed applications (SAAS) from the model.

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
| `--no-wait` | false | Has no effect; accepted for compatibility, requires --force |

## Examples

    juju remove-saas hosted-mysql
    juju remove-saas -m test-model hosted-mariadb



## Details
Removing a consumed (SAAS) application will terminate any relations that
application has, potentially leaving any related local applications
in a non-functional state.

Give each SAAS application's local name from the SAAS section of
`juju status`. Any name that does not match a SAAS application in the
model is skipped without an error.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/saas-application/