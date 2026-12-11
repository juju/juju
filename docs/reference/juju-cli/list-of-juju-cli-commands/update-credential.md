(command-juju-update-credential)=
# `juju update-credential`
> See also: [add-credential](#command-juju-add-credential), [credentials](#command-juju-credentials), [remove-credential](#command-juju-remove-credential), [set-credential](#command-juju-set-credential)

**Aliases:** update-credentials

## Summary
Updates cloud credentials on this client or on a controller.

## Usage
```text
juju update-credential [options] [<cloud-name> [<credential-name>]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `-f`, `--file` |  | The YAML file containing credential details to update |
| `--force` | false | Request a forced controller update (controller superuser only) |
| `--region` |  | Cloud region to use when preparing the credential |

## Examples

    juju update-credential aws mysecrets
    juju update-credential -f mine.yaml
    juju update-credential -f mine.yaml --client
    juju update-credential aws -f mine.yaml
    juju update-credential azure --region brazilsouth -f mine.yaml
    juju update-credential -f mine.yaml --controller mycontroller --force


## Details
Read replacement material from the client cache or a credentials YAML
file supplied with `--file`. Supply a cloud name when reading the
cache.

Use the `--controller` option to update a credential definition on
a controller. Use the `--client` option to update the definition on this
client, not on other clients.

Use `--region` to select the region for credential preparation.
To switch just one model to a different credential, use `juju set-credential`
instead. Before requesting a forced controller update, see the Credential
reference for its limits.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/credential/