(command-juju-default-region)=
# `juju default-region`
> See also: [add-credential](#command-juju-add-credential)

**Aliases:** set-default-region

## Summary
Gets, sets, or unsets the default region for a cloud on this client.

## Usage
```text
juju default-region [options] <cloud name> [<region>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--reset` | false | Reset default region for the cloud |

## Examples

Set the default region for the `azure-china` cloud to `chinaeast`:

    juju default-region azure-china chinaeast

Get the default region for the `azure-china` cloud:

    juju default-region azure-china

Unset the default region for the `azure-china` cloud:

    juju default-region azure-china --reset


## Details

Set a region preference for this client by passing a region from the cloud
definition. Add a client credential for the cloud before setting a preference
so the client retains it. Omit the region to read the preference, or use
`--reset` without a region to clear it.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/