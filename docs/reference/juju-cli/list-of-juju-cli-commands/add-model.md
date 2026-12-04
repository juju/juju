(command-juju-add-model)=
# `juju add-model`
> See also: [model-config](#command-juju-model-config), [model-defaults](#command-juju-model-defaults), [add-credential](#command-juju-add-credential), [autoload-credentials](#command-juju-autoload-credentials)

## Summary
Adds a workload model.

## Usage
```text
juju add-model [options] <model name> [cloud|region|(cloud/region)]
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

    juju add-model payments

Create a model in a named region with a named credential:

    juju add-model payments aws/us-east-1 --credential production-deploy

Create a model with settings from a file and an inline override:

    juju add-model payments aws/us-east-1 --config model.yaml --config image-stream=daily


## Details
Select a cloud by name, or use `cloud/region` to specify a region on
that cloud. Omit the selector only when the CLI can list exactly one
cloud available to you. A bare name can be tried as a cloud name, so
use `cloud/region` rather than a bare region.

Use a model name that starts with a lowercase ASCII letter or digit.
The rest of the name can also contain hyphens.

`--owner` selects the model-name qualifier; it does not grant model
access to that user. Only a controller superuser can select another user.

With `--credential NAME`, the CLI first looks for that name on this
client. It uploads a matching local copy under the selected user's name,
even if that replaces a controller copy. If there is no local match, it
looks for the named credential on the controller.

If you omit `--credential` on a cloud that supports empty
authentication, the CLI leaves credential selection to the controller.

On a cloud that requires authentication, the CLI looks for a single
credential for the selected user and cloud on the controller, then tries
local selection. A locally selected name must already exist on the controller.
To upload a local copy as part of model creation, name it explicitly.

Use `--config` for initial model settings. Add SSH keys after model
creation with `juju add-ssh-key`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/