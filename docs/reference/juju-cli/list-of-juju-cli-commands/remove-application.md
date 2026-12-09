(command-juju-remove-application)=
# `juju remove-application`
> See also: [scale-application](#command-juju-scale-application), [show-application](#command-juju-show-application)

## Summary
Remove applications from the model.

## Usage
```text
juju remove-application [options] <application> [<application>...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--destroy-storage` | false | Destroy storage attached to application units |
| `--dry-run` | false | Print what this command would remove without removing |
| `--force` | false | Bypass some normal cleanup checks |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-prompt` | false | Do not ask for confirmation. Overrides `mode` model config setting |
| `--no-wait` | false | Request zero wait (requires --force) |

## Examples

    juju remove-application hadoop
    juju remove-application --force hadoop
    juju remove-application --dry-run hadoop
    juju remove-application -m test-model mariadb


## Details

Removing an application starts cleanup of its relations and units, and can
retire machines no longer needed by other workloads. Save needed logs, check
the units' storage and back up your data before removing the application.
`--dry-run` lists the named applications' units and classifies their attached
storage without starting removal. `--destroy-storage` requests destruction
of storage that would otherwise be detached. Storage that cannot be detached
can be destroyed even without that flag.

The CLI can prompt before applying a removal. `--no-prompt` skips confirmation.
The controller application cannot be removed with this command. When removing
more than one application, some can start removal while others fail.

`--force` can bypass normal cleanup checks and prevent clean shutdown. Use it
only when ordinary removal cannot proceed. `--no-wait` requires `--force` and
requests zero wait; it does not make cleanup synchronous. A successful
request is not a report that removal has completed.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/