(command-juju-update-k8s)=
# `juju update-k8s`
> See also: [add-k8s](#command-juju-add-k8s), [remove-k8s](#command-juju-remove-k8s)

## Summary
Updates an existing Kubernetes endpoint used by Juju.

## Usage
```text
juju update-k8s [options] <k8s name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `-f` |  | The path to a cloud definition file |

## Examples

    juju update-k8s microk8s
    juju update-k8s myk8s -f path/to/k8s.yaml
    juju update-k8s myk8s -f path/to/k8s.yaml --controller mycontroller
    juju update-k8s myk8s --controller mycontroller
    juju update-k8s myk8s --client --controller mycontroller -f path/to/k8s.yaml
    juju update-k8s myk8s --client -f path/to/k8s.yaml


## Details

Update Kubernetes cloud information on this client and/or on a controller.

Use `--controller` to update a Kubernetes cloud on a controller.
Supply a Juju cloud definition file with `-f`, or omit it to use the
definition already known to this client.

Use `--client` and `-f` to replace a personal Kubernetes
cloud definition on this client. For a built-in cloud such as MicroK8s,
update by name without a file.