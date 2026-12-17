(command-juju-switch)=
# `juju switch`
> See also: [controllers](#command-juju-controllers), [models](#command-juju-models), [show-controller](#command-juju-show-controller)

## Summary
Selects or identifies the current controller and model.

## Usage
```text
juju switch [options] [<controller>|<model>|<controller>:|:<model>|<controller>:<model>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt; |

## Examples

Identify the current selection:

    juju switch

Select a model on the current controller by its short name:

    juju switch my-model

Select a registered controller by name:

    juju switch my-controller

Select a model on another controller using your username as its qualifier:

    juju switch my-controller:my-model

Select another controller without changing its model:

    juju switch my-controller:

Select a model without checking for a controller of the same name:

    juju switch :my-model

Select a model with the model flag:

    juju switch -m my-model

Select a model on another controller with the model flag:

    juju switch -m my-controller:my-model

Select a controller with the controller flag:

    juju switch -c my-controller

Select a model whose qualifier is `alice` on another controller:

    juju switch my-controller:alice/my-model

Return to the previous controller or model, depending on what last changed:

    juju switch -

Return to the previous model on this controller:

    juju switch -m -

Return to the previous controller at its current model:

    juju switch -c -


## Details

Without an argument, show the selected controller and the last model
selected on it, or just the controller if no model is selected.
`JUJU_CONTROLLER` or the controller prefix of `JUJU_MODEL`
can change which controller is reported.

A name without a colon selects a registered controller first; if none
matches, Juju looks for a model on the current controller.
`my-controller:` selects that controller without changing its model.
`:my-model` selects a model on the current controller.

A short model name uses your username on the target controller as its
qualifier. If the qualifier differs, include it, for example
`my-controller:alice/my-model`.

Use a hyphen to return to the previous selection, as shown below.
Switching fails while `JUJU_MODEL` or `JUJU_CONTROLLER`
overrides the target. Unset the override before switching.
If a switch to another controller fails, run `juju switch` to check
the current selection before proceeding.

In the `juju models` table, an asterisk marks the current model
if it appears in the list.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/