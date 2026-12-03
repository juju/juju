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
    juju update-k8s myk8s --client --controller mycontroller
    juju update-k8s myk8s --client -f path/to/k8s.yaml


## Details

Use `--client` to update the client or
`--controller <controller>` to update a named controller. Use
`-f` to supply a Juju cloud definition file. Without a file,
Juju looks up the definition on this client. A built-in cloud such as
MicroK8s does not accept a replacement file.

For a built-in cloud, the client can also attempt a separate credential
update on the controller. Check both outcomes if an update fails.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/