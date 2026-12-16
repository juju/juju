(command-juju-clouds)=
# `juju clouds`
> See also: [add-cloud](#command-juju-add-cloud), [credentials](#command-juju-credentials), [controllers](#command-juju-controllers), [regions](#command-juju-regions), [default-credential](#command-juju-default-credential), [default-region](#command-juju-default-region), [show-cloud](#command-juju-show-cloud), [update-cloud](#command-juju-update-cloud), [update-public-clouds](#command-juju-update-public-clouds)

**Aliases:** list-clouds

## Summary
Lists clouds available to Juju.

## Usage
```text
juju clouds [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--all` | false | Include public client clouds without registered credentials |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Examples

    juju clouds
    juju clouds --format yaml
    juju clouds --controller mycontroller
    juju clouds --controller mycontroller --client
    juju clouds --client


## Details

Display the fundamental properties for each cloud known to Juju: name, number of regions,
number of registered credentials, default region, type, etc.

Clouds known to this client are the clouds known to Juju out of the box
along with any which have been added with `add-cloud --client`. These clouds can be
used to create a controller and can be displayed using the `--client`option.
Use `--all` to include public client clouds without registered credentials.
This option does not change which clouds you can see on a controller.

"Clouds may be listed that are co-hosted with the Juju client.  When the LXD hypervisor
is detected, the 'localhost' cloud is made available.  When a MicroK8s installation is
detected, the 'microk8s' cloud is displayed.

Use the `--controller` option to list clouds from a controller.
Use the `--client`option to list clouds from this client.

This command's default output format is `tabular`. Use `json` and `yaml` for
machine-readable output.

Cloud metadata sometimes changes, e.g., providers add regions. Use the `update-public-clouds`
command to update public clouds or `update-cloud` to update other clouds.
Use the `regions` command to list a cloud's regions.
Use the `show-cloud` command to get more detail, such as regions and endpoints.