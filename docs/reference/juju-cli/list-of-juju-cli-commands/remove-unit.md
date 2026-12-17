(command-juju-remove-unit)=
# `juju remove-unit`
> See also: [remove-application](#command-juju-remove-application), [scale-application](#command-juju-scale-application)

## Summary
Remove application units from the model.

## Usage
```text
juju remove-unit [options] <unit> [...] | <application> --num-units <count>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--destroy-storage` | false | Request destruction of storage owned by the unit (machine models only) |
| `--dry-run` | false | Preview named unit removal and storage effects (machine models only) |
| `--force` | false | Allow named unit removal to bypass normal cleanup; no effect on Kubernetes scale |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-prompt` | false | Do not ask for confirmation. Overrides `mode` model config setting |
| `--no-wait` | false | Explicitly request zero maximum wait for forced named removal |
| `--num-units` | 0 | Decrease desired scale by this many units (Kubernetes only) |

## Examples

Preview removal of wordpress/2 and its storage consequences on machines:

    juju remove-unit --dry-run wordpress/2

Remove three named machine units:

    juju remove-unit wordpress/2 wordpress/3 wordpress/4

Remove a machine unit and request destruction of storage it owns:

    juju remove-unit wordpress/2 --destroy-storage

Force removal of a machine unit after normal recovery has failed:

    juju remove-unit wordpress/2 --force

Explicitly request zero wait for forced removal of machine unit wordpress/2:

    juju remove-unit wordpress/2 --force --no-wait

Reduce a Kubernetes application's desired unit count by two, without choosing units:

    juju remove-unit wordpress --num-units 2


## Details

On machines, supply one or more principal unit names, separated by spaces.
Back up needed data outside the host. Use `--dry-run` to review each storage
ID before removal. By default, the preview lists detachable storage for
detachment and the rest for removal. Include `--destroy-storage` only if you
intend to destroy storage owned by the unit.

The CLI asks for confirmation if the model requires prompts or the CLI cannot
read its mode from the model configuration. `--no-prompt` suppresses confirmation.

A successful request schedules removal; it does not wait for disappearance.
After an error, check every named unit before retrying. Removing the last
unit does not remove the application.

Use `--force` only as a last resort. It can remove a unit before the workload
shuts down cleanly or its storage detaches. `--no-wait` requires `--force`.
It explicitly requests a zero maximum wait; omitting it does not add a grace
period.

On Kubernetes, check the units and back up data before reducing scale. Supply
one application name and a positive `--num-units` count.
This reduces desired scale. It cannot select particular units, preview storage,
or request its destruction. Neither force option speeds up scaling.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/