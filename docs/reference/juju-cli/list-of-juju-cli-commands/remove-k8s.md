(command-juju-remove-k8s)=
# `juju remove-k8s`
> See also: [add-k8s](#command-juju-add-k8s)

## Summary
Removes a k8s cloud from Juju.

## Usage
```text
juju remove-k8s [options] <k8s name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |

## Examples

    juju remove-k8s myk8scloud
    juju remove-k8s myk8scloud --client
    juju remove-k8s --controller mycontroller myk8scloud


## Details

Use `--controller <controller>` to remove the cloud from a
named controller or `--client` to remove its local definition
and local credentials. Check that the selected name is your Kubernetes cloud.
When both targets are selected, the CLI attempts to clean up credential
resources on the cluster before it asks the controller to remove the cloud.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/