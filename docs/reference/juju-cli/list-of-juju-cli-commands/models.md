(command-juju-models)=
# `juju models`
> See also: [add-model](#command-juju-add-model)

**Aliases:** list-models

## Summary
Lists models a user can access on a controller.

## Usage
```text
juju models [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--all` | false | List all models on the controller (controller superuser only) |
| `-c`, `--controller` |  | Controller to operate in |
| `--exact-time` | false | Use full timestamps |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `--user` |  | List models with a direct grant for this user (controller superuser required for another user) |
| `--uuid` | false | Include model UUIDs in the table |

## Examples

List models you have direct access to:

    juju models

List models Bob has direct access to, as a controller superuser:

    juju models --user bob

List all models on the current controller as a controller superuser:

    juju models --all


## Details

By default, list models on the selected controller to which you have
direct access. Use `--user` to list models for a particular user or
`--all` to list all models without per-user access and connection details.

The table marks the current model with an asterisk if it appears in the
results. YAML and JSON always include model UUIDs.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/