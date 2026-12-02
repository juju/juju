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

Force removal of `db-space` and skip the confirmation prompt:

	juju remove-space db-space --force -y


## Details
Give the name of an existing space. Select a current model on the target
controller before running the command, even when using `--model`.
If an error reports a model constraint when you target a different model,
the message can name the current model. Check the target before you change
its constraints.

With `--force`, the command previews dependencies and asks for
confirmation. `--yes` skips both the preview and the prompt.

Do not use `--force` on a space whose name matches the controller's
`juju-mgmt-space` setting. The command can print a success
message even though Juju does not remove that space.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/