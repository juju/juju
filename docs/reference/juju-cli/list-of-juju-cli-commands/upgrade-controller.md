(command-juju-upgrade-controller)=
# `juju upgrade-controller`
> See also: [upgrade-model](#command-juju-upgrade-model)

## Summary
Upgrades Juju on a controller.

## Usage
```text
juju upgrade-controller [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--agent-stream` |  | Check this agent stream for upgrades |
| `--agent-version` |  | Upgrade to specific version |
| `--build-agent` | false | Build a local version of the agent binary for development (machine clouds only) |
| `-c`, `--controller` |  | Controller to operate in |
| `--dry-run` | false | Don't change anything, just report what would be changed |
| `--ignore-agent-versions` | false | Accepted for compatibility; does not bypass the controller readiness check |
| `--timeout` | 10m0s | Accepted for compatibility; does not limit or cancel the rollout |
| `-y`, `--yes` | false | Accepted for compatibility; this command does not prompt for confirmation |

## Examples

    juju upgrade-controller --dry-run
    juju upgrade-controller --agent-version 4.1.2


## Details

Request an in-place patch upgrade of the current controller, or select a
controller with `-c`. The CLI requires controller superuser access.

Use `--dry-run` to check the candidate without starting an upgrade.
Use `--agent-version` for a specific patch. If omitted, Juju selects
the latest available patch from the selected agent stream, defaulting to
the current stream.

The request does not wait for controller instances to finish upgrading.
Use `juju model-config -m controller agent-version` to read the
current controller model's configured target, not the version running on
every instance.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/