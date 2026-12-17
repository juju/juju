(command-juju-reload-spaces)=
# `juju reload-spaces`
> See also: [spaces](#command-juju-spaces), [add-space](#command-juju-add-space), [show-space](#command-juju-show-space), [move-to-space](#command-juju-move-to-space)

## Summary
Reload spaces or just subnets from the model's cloud.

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
Reloads spaces and their subnets from the model's cloud, or just subnets
if the cloud does not supply spaces.