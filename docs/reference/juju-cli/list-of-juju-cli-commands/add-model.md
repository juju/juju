(command-juju-add-model)=
# `juju add-model`
> See also: [model-config](#command-juju-model-config), [model-defaults](#command-juju-model-defaults), [add-credential](#command-juju-add-credential), [autoload-credentials](#command-juju-autoload-credentials)

## Summary
Adds a workload model.

## Usage
```text
juju add-model [options] <model name> [cloud[/region]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--config` |  | Specify the path to a YAML model configuration file or individual configuration options (`--config config.yaml [--config key=value ...]`) |
| `--credential` |  | Specify the credential to be used by the model |
| `--no-switch` | false | Choose not to switch to the newly created model |
| `--owner` |  | Select the user qualifier for the model name (controller superuser for another user) |
| `--target-controller` |  | The name of a JAAS managed controller to add a model to |

## Examples

Create a model when the controller lists exactly one cloud for your account:

    juju add-model my-model

Create a model in a region of a named cloud:

    juju add-model my-model aws/us-east-1

Create a model with settings from a file and an inline override:

    juju add-model my-model --config my-config.yaml --config image-stream=daily

Create a model with a named credential:

    juju add-model my-model --credential my-credential


## Details
To add a model, you must specify a model name. Model names may only contain
lowercase ASCII letters, digits and hyphens, and may not start with a hyphen.

Select a cloud by name, or use `cloud/region` to specify a region on
that cloud. A region name by itself can be treated as a cloud name.
Without a selector, Juju needs to list exactly one cloud available to you.
If it lists more than one, the command reports the choices in an error;
run it again with a cloud or `cloud/region`.

`--owner` selects the model-name qualifier; it does not grant model
access to that user. Only a controller superuser can select another user.

With `--credential NAME`, the CLI uploads a matching local credential
under the selected user's name. This can replace the controller's copy.
If there is no local match, the CLI uses the named credential on the controller.

Without `--credential`, the CLI does not upload a credential. If the cloud
supports empty authentication, the CLI leaves credential selection to the
controller. Otherwise, the CLI uses the selected user's credential for that
cloud if the controller has exactly one. If it instead selects a credential
by name locally, that name must already exist on the controller.

Use `--config` for initial model settings. Add SSH keys after model
creation with `juju add-ssh-key`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/