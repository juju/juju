(command-juju-remove-space)=
# `juju remove-space`
> See also: [add-space](#command-juju-add-space), [spaces](#command-juju-spaces), [reload-spaces](#command-juju-reload-spaces), [rename-space](#command-juju-rename-space), [show-space](#command-juju-show-space)

## Summary
Remove a network space.

## Usage
```text
juju remove-space [options] <name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--force` | false | Allow removal despite space constraints, bindings or exposure; cannot remove the management space |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-y`, `--yes` | false | Do not prompt for confirmation |

## Examples

Remove a space by name:

	juju remove-space db-space

Remove a space by name with force, without need for confirmation:

	juju remove-space db-space --force -y


## Details
Removes an existing Juju network space with the given name.

A space whose name matches the controller's `juju-mgmt-space` setting
cannot be removed, even with `--force`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/