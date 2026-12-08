(command-juju-resolved)=
# `juju resolved`
**Aliases:** resolve

## Summary
Mark unit hook errors for retry or skip.

## Usage
```text
juju resolved [options] <unit> [...] | --all
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--all` | false | Select all units with an agent error in the model |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-retry` | false | Do not re-execute failed hooks on the unit |

## Examples

Retry the failed hook on mysql/0 after correcting its cause:

    juju resolved mysql/0

Retry failed hooks on two named mysql units:

    juju resolved mysql/0 mysql/1

Skip the failed hook on mysql/0 when it is safe to continue without it:

    juju resolved mysql/0 --no-retry

Retry failed hooks on every unit with an agent error in the selected model:

    juju resolved --all


## Details

After diagnosing a failed hook, supply distinct numbered unit names, or use
`--all` without names for every unit with an agent error in the selected model.
The default asks the agent to retry. `--no-retry` tells it to skip the failed
hook; skipping does not fix the cause. A successful request does not wait for
recovery. Named requests can have mixed results; check status before retrying.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/