(command-juju-reload-spaces)=
# `juju reload-spaces`
> See also: [spaces](#command-juju-spaces), [add-space](#command-juju-add-space), [show-space](#command-juju-show-space), [move-to-space](#command-juju-move-to-space)

## Summary
Refresh spaces or subnets from the model's cloud.

## Usage
```text
juju reload-spaces [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

	juju reload-spaces


## Details
The cloud determines whether the command reloads spaces or subnets. To check
the inventory after reloading, run `juju spaces`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/