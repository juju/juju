(command-juju-show-secret-backend)=
# `juju show-secret-backend`
> See also: [add-secret-backend](#command-juju-add-secret-backend), [secret-backends](#command-juju-secret-backends), [remove-secret-backend](#command-juju-remove-secret-backend), [update-secret-backend](#command-juju-update-secret-backend)

## Summary
Displays the specified secret backend.

## Usage
```text
juju show-secret-backend [options] <backend-name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-c`, `--controller` |  | Controller to operate in |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `--reveal` | false | Include sensitive backend config content |

## Examples

Display the `myvault` secret backend:

    juju show-secret-backend myvault

Display the `myvault` secret backend with sensitive config content:

    juju show-secret-backend myvault --reveal


## Details

Displays the specified secret backend, in YAML by default or JSON. The `id`
field is omitted whenever the backend's ID is a UUID (built-in or user-added)
and is shown only for a non-UUID `--import-id`. `--reveal` includes sensitive
backend config settings (not stored secret values, and not an omitted `id`).

If no backend matches the given name, the command prints
`no secret backends have been added to this controller` and exits without
formatted output, even when other backends exist on the controller.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/