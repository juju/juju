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

Use `--client` to list clouds known to this client or
`--controller <controller>` to list clouds on a named controller.
With neither flag, the command queries the client and the current controller,
if one is selected. Use both flags with `--format tabular` to compare
the client with a named controller. In JSON or YAML output the controller
entry takes precedence when the same cloud name exists on both sides.

The default client list omits public clouds that have no registered client
credentials. Use `--all` to include them. This option does not
change which clouds you can see on a controller.

The client list can include public, personal and built-in clouds. A local
LXD installation can appear as `localhost` and MicroK8s as `microk8s`.

The command also requests details for the clouds the controller lists.
If that step fails, the command does not print that controller's clouds.

This command's default output format is `tabular`. Use `json` and `yaml` for
machine-readable output.

Cloud metadata sometimes changes, e.g., providers add regions. Use the `update-public-clouds`
command to update public clouds or `update-cloud` to update other clouds.
Use the `regions` command to list a cloud's regions.
Use the `show-cloud` command to get more detail, such as regions and endpoints.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/cloud/