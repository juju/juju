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

Select a model by its full name:

    juju switch production:alice/payments

Return to the previous controller or model, depending on what last changed:

    juju switch -

Return to the previous model on this controller:

    juju switch -m -

Return to the previous controller at its current model:

    juju switch -c -


## Details

Without an argument, show the selected controller and its remembered
model, or just the controller if it has no remembered model. An
environment override can change which controller the command reports.

A bare name selects a registered controller first; if none matches, the
CLI looks for a model on the current controller. A bare model name uses
the signed-in account as its qualifier. Use `controller:qualifier/model`
to select an unambiguous target. `controller:` selects the controller
and keeps its remembered model if it has one; `:model` selects a model on the
current controller.

The command refuses to switch while `JUJU_MODEL` or `JUJU_CONTROLLER`
overrides the target. If switching across controllers fails, check the
current selection before proceeding.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/