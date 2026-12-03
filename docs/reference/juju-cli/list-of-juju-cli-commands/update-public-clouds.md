(command-juju-update-public-clouds)=
# `juju update-public-clouds`
> See also: [clouds](#command-juju-clouds)

## Summary
Updates public cloud information available to Juju.

## Usage
```text
juju update-public-clouds [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |

## Examples

    juju update-public-clouds
    juju update-public-clouds --client
    juju update-public-clouds --controller mycontroller


## Details

Use `--client` to refresh the client public-cloud catalogue, or
`--controller <controller>` to refresh matching definitions
already on a controller. Check individual update failures in the output
before relying on the controller's definitions.
Run this command periodically to pick up changes such as new regions or endpoints.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/