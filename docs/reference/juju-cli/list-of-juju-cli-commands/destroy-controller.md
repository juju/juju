(command-juju-destroy-controller)=
# `juju destroy-controller`
> See also: [kill-controller](#command-juju-kill-controller), [unregister](#command-juju-unregister)

## Summary
Destroys a controller.

## Usage
```text
juju destroy-controller [options] <controller name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--destroy-all-models` | false | Destroy all models in the controller |
| `--destroy-storage` | false | Request destruction of persistent storage in workload models |
| `--force` | false | Request forced removal; does not override command blocks |
| `--model-timeout` | -1s | Accepted with `--force` for compatibility, but does not impose a time limit |
| `--no-prompt` | false | Do not ask for confirmation |
| `--no-wait` | false | Accepted for compatibility; does not skip the client's wait |
| `--release-storage` | false | Release storage in workload models from Juju's management |

## Examples

Destroy the controller and all models. If Juju detects persistent storage,
the command fails unless you supply a storage option.

    juju destroy-controller --destroy-all-models mycontroller

Destroy the controller and all models, destroying
any remaining persistent storage.

    juju destroy-controller --destroy-all-models --destroy-storage mycontroller

Destroy the controller and all models, releasing persistent storage in
workload models from Juju's control.

    juju destroy-controller --destroy-all-models --release-storage mycontroller

Request forced destruction of the controller and all models.

    juju destroy-controller --destroy-all-models --force mycontroller


## Details
All workload models running on the controller will first
need to be destroyed, either in advance, or by
specifying `--destroy-all-models`.

If the command detects persistent storage, you must supply either
`--destroy-storage` or `--release-storage`. These flags apply
to workload models; `--release-storage` does not protect storage in the
controller model.

`--force` can proceed without clean shutdown and leave resources behind,
but does not override command blocks. `--no-wait` does not skip the
client's wait, and `--model-timeout` does not impose a time limit.
It is recommended to use graceful destroy (without `--force`).