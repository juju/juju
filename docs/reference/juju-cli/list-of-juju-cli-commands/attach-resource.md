(command-juju-attach-resource)=
# `juju attach-resource`
> See also: [resources](#command-juju-resources), [charm-resources](#command-juju-charm-resources)

## Summary
Update a resource for an application.

## Usage
```text
juju attach-resource [options] application <resource name>=<resource>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju attach-resource easyrsa easyrsa=./EasyRSA-3.0.7.tgz

    juju attach-resource ubuntu-k8s ubuntu_image=ubuntu

    juju attach-resource redis-k8s redis-image=redis


## Details

Supply one resource declared by the application's charm as `<name>=<value>`.

For a file resource, use the path to a local file. For an OCI image
resource, use a registry image reference or the path to a JSON or YAML
file containing the reference and any pull credentials.

To select a published Charmhub resource revision instead of uploading
content, use `juju refresh --resource`.

Further reading: https://canonical.com/juju/docs/juju-cli/latest/reference/resource-charm/