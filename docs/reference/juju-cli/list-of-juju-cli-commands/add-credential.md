(command-juju-add-credential)=
# `juju add-credential`
> See also: [credentials](#command-juju-credentials), [remove-credential](#command-juju-remove-credential), [update-credential](#command-juju-update-credential), [default-credential](#command-juju-default-credential), [default-region](#command-juju-default-region), [autoload-credentials](#command-juju-autoload-credentials)

## Summary
Adds cloud credentials to this client, a controller, or both.

## Usage
```text
juju add-credential [options] <cloud name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `-f`, `--file` |  | The YAML file containing credentials to add |
| `--region` |  | Cloud region to use when preparing the credential |

## Examples

    juju add-credential google
    juju add-credential google --client
    juju add-credential google -c mycontroller
    juju add-credential aws -f ~/credentials.yaml -c mycontroller
    juju add-credential aws -f ~/credentials.yaml
    juju add-credential aws -f ~/credentials.yaml --client


## Details

When called with only the `<cloud name>` argument, `juju add-credential` prompts
interactively to add a credential specific to the cloud provider.

Use `-f <credentials.yaml>` (`--file`) to read credential entries for the
named cloud from a YAML file. For non-interactive import, also specify
`--client`, `--controller`, or both. Use `--region` to select the region
for credential preparation.

A credentials file maps cloud names to named entries:

    credentials:
      aws:
        <credential-name>:
          auth-type: access-key
          access-key: <key>
          secret-key: <key>

Each `<credential-name>` must be unique within `<cloud-name>`. File import skips
an existing local credential name (use `juju update-credential` to replace a
local entry), whereas uploading with `--controller` replaces any existing
controller credential under that name for all models bound to it.

This command does not set default regions nor default credentials for the
cloud. The commands `juju default-region` and `juju default-credential`
provide that functionality.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/credential/