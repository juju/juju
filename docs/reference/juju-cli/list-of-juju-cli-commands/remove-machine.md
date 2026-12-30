(command-juju-remove-machine)=
# `juju remove-machine`
> See also: [add-machine](#command-juju-add-machine)

## Summary
Removes one or more machines from a model.

## Usage
```text
juju remove-machine [options] <machine-id> ...
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--dry-run` | false | Preview the removal without applying it |
| `--force` | false | Schedule forced removal, including dependants |
| `--keep-instance` | false | Request retention of the backing cloud instance |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-prompt` | false | Do not ask for confirmation. Overrides `mode` model config setting |
| `--no-wait` | false | Schedule forced removal without a grace period (requires --force) |

## Examples

    juju remove-machine 5
    juju remove-machine 6 --force
    juju remove-machine 6 --force --no-wait
    juju remove-machine 7 --keep-instance


## Details

Pass the machine IDs shown by `juju status`. Use `--dry-run`
to preview the affected machines, units and unit storage without removing
them. The preview is not a complete list of machine-owned storage.

Use `--keep-instance` to request retention of the backing cloud
instance. Use `--force` only as a last resort. With `--force`,
`--no-wait` schedules forced removal without a grace period; it does
not wait for cleanup to complete.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/