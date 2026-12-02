(command-juju-move-to-space)=
# `juju move-to-space`
> See also: [add-space](#command-juju-add-space), [spaces](#command-juju-spaces), [reload-spaces](#command-juju-reload-spaces), [rename-space](#command-juju-rename-space), [show-space](#command-juju-show-space), [remove-space](#command-juju-remove-space)

## Summary
Move existing subnets into a network space.

## Usage
```text
juju move-to-space [options] [--format yaml|json] <name> <CIDR1> [ <CIDR2> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--force` | false | Move subnets despite conflicts with machine space constraints or application bindings. |
| `--format` | human | Specify output format (human&#x7c;json&#x7c;tabular&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |

## Examples

Move two existing subnets into the `db-space` space:

	juju move-to-space db-space 172.31.1.0/28 172.31.16.0/20


## Details
Give an existing destination space and the CIDRs of the subnets to move.
Use CIDRs that each identify one existing subnet in the model. If the
command reports an error getting subnet tags, check for missing or
shared CIDRs in the model's cloud network inventory.

The default output lists the subnets that actually moved.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/