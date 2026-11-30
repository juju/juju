(command-juju-detach-storage)=
# `juju detach-storage`
> See also: [storage](#command-juju-storage), [attach-storage](#command-juju-attach-storage)

## Summary
Detaches storage from units.

## Usage
```text
juju detach-storage [options] <storage> [<storage> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--force` | false | Forcefully detach storage |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

Detach osd-devices/2 from all its units after stopping workload use and
checking each unit can spare the device:

    juju detach-storage osd-devices/2

Force-detach osd-devices/2, removing the attachment even if its unit has not
finished the storage-detaching hook:

    juju detach-storage --force osd-devices/2


## Details

Detach each specified instance from all units using it. This command
supports machine models only; it refuses to run on a Kubernetes model.
Supply Juju storage IDs from juju storage. Stop workload use first. The
instance stays in the model after detaching, keeping its storage ID;
reattach, remove or release it separately. If the request fails, inspect
each instance with show-storage to find which units still have attachments
before retrying.

Use `--force` to remove the attachment resource even if the unit's
storage-detaching hook has not finished within the wait period; it does not
bypass the charm's minimum-storage-count check.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/storage/