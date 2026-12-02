(command-juju-remove-secret-backend)=
# `juju remove-secret-backend`
> See also: [add-secret-backend](#command-juju-add-secret-backend), [secret-backends](#command-juju-secret-backends), [show-secret-backend](#command-juju-show-secret-backend), [update-secret-backend](#command-juju-update-secret-backend)

## Summary
Removes a secret backend from the controller.

## Usage
```text
juju remove-secret-backend [options] <backend-name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-c`, `--controller` |  | Controller to operate in |
| `--force` | false | Force removal of a user-added backend even if secret revisions still reference it |

## Examples

Remove the `myvault` secret backend:

    juju remove-secret-backend myvault

Force removal of the user-added `myvault` backend even if secret revisions still reference it:

    juju remove-secret-backend myvault --force


## Details

Removes a secret backend from the controller without a confirmation prompt.
Ordinary removal fails if any secret revision still references the backend.
For the built-in backends (`internal` and `kubernetes`), the command reports
that the backend still contains secret content even when it is empty, because
built-in backends cannot be removed.

If revisions still reference a user-added backend, `--force` removes the
registration without moving or deleting remote values, so user and charm
secrets with revisions on that backend can become unreadable. `--force` cannot
remove a built-in backend. Models selecting a removed backend revert to `auto`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/