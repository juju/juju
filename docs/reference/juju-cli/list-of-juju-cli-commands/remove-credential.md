(command-juju-remove-credential)=
# `juju remove-credential`
> See also: [add-credential](#command-juju-add-credential), [autoload-credentials](#command-juju-autoload-credentials), [credentials](#command-juju-credentials), [default-credential](#command-juju-default-credential), [set-credential](#command-juju-set-credential), [update-credential](#command-juju-update-credential)

## Summary
Removes Juju credentials for a cloud.

## Usage
```text
juju remove-credential [options] <cloud name> <credential name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `--force` | false | Remove the controller credential even if models use it, clearing their credential bindings |

## Examples

    juju remove-credential google credential_name
    juju remove-credential google credential_name --client
    juju remove-credential google credential_name -c mycontroller
    juju remove-credential google credential_name -c mycontroller --force



## Details
The credential to be removed is specified by a credential name.
Credential names, and optionally the corresponding authentication
material, can be listed with `juju credentials`.

Use the `--controller` option to remove credentials from a controller.
Before removing a controller credential that models use, switch the
models to a replacement with `juju set-credential`. Do not use
`--force` as a substitute for switching them.

Use the `--client` option to remove credentials from the current client.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/credential/