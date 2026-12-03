(command-juju-consume)=
# `juju consume`
> See also: [integrate](#command-juju-integrate), [offer](#command-juju-offer), [remove-saas](#command-juju-remove-saas)

## Summary
Add a remote offer to the model.

## Usage
```text
juju consume [options] [<controller>:]<remote offer path> [<local application name>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju consume othermodel.mysql
    juju consume prod/othermodel.mysql
    juju consume anothercontroller:prod/othermodel.mysql


## Details
Adds a remote offer to the model. Relations can be created later using `juju integrate`.

The path to the remote offer is formatted as follows:

    [<controller name>:][<model qualifier>/]<model name>.<offer name>

If the controller name is omitted, Juju uses the target model's controller.
If the model qualifier is omitted, Juju uses the user logged in to that
controller, even when the offer is on another controller.

`<local application name>` defaults to the offer name. If the model has
already consumed the offer, the command still prints the requested or default
name without changing the existing SAAS application's name; check `juju status`
for the name in use.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/offer/