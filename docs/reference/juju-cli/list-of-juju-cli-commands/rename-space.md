(command-juju-rename-space)=
# `juju rename-space`
> See also: [add-space](#command-juju-add-space), [spaces](#command-juju-spaces), [reload-spaces](#command-juju-reload-spaces), [remove-space](#command-juju-remove-space), [show-space](#command-juju-show-space)

## Summary
Rename a network space.

## Usage
```text
juju rename-space [options] <old-name> <new-name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--rename` |  | Ignored; give the new name as the second positional argument |

## Examples

Rename a space from `db` to `fe`:

	juju rename-space db fe


## Details
Give the current name and the new name as positional arguments. The
`--rename` option is accepted but does not set the new name.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/