(command-juju-destroy-model)=
# `juju destroy-model`
> See also: [destroy-controller](#command-juju-destroy-controller)

## Summary
Terminate all machines/containers and resources for a non-controller model.

## Usage
```text
juju destroy-model [options] [<controller name>:]<model name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--destroy-storage` | false | Destroy all storage instances in the model |
| `--force` | false | Request forced removal of the model |
| `--no-prompt` | false | Do not ask for confirmation |
| `--no-wait` | false | Accepted with --force; does not skip polling for model removal |
| `--release-storage` | false | Release all storage instances from the model, and management of the controller, without destroying them |
| `-t`, `--timeout` | -1s | Accepted with --force; not used by the controller for model destruction |

## Examples

Destroy a model with no persistent storage:

    juju destroy-model my-model

Destroy a model and keep its persistent storage:

    juju destroy-model my-model --release-storage

Destroy a model and request destruction of its persistent storage:

    juju destroy-model my-model --destroy-storage


## Details

Requests irreversible removal of the specified model and its applications,
machines or containers, and other resources. The CLI asks for the model
name to confirm unless you pass `--no-prompt`.

This command refuses to destroy the controller model. `juju destroy-controller`
tears down the controller itself, not just its model.

If the target model has persistent storage, choose `--release-storage`
to retain the backing or `--destroy-storage` to request its destruction.
The two options are mutually exclusive. Force does not make that choice.

Use `--force` only when normal destruction cannot complete. Forced
removal can proceed before resources finish shutting down or being cleaned
up. Check for resources that may need manual cleanup.

After the controller accepts the request, the CLI polls for removal.
It still polls with `--no-wait`. Do not rely on `--timeout`
to limit the operation: the controller does not use this flag for
model destruction. If the command is interrupted or reports a status
lookup problem without confirming removal, check the controller.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/