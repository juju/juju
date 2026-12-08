(hook-command-juju-log)=
# `juju-log`
## Summary
Writes a message to Juju logs.

## Usage
```text
juju-log [options] <message>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--debug` | false | Sends message at debug level. |
| `--format` |  | (DEPRECATED) Specifies the message format. |
| `-l`, `--log-level` | INFO | Sends message at the given level. |

## Examples

    juju-log -l 'WARN' Something has transpired


## Details
Use this hook command to write through the unit's logger. The unit's
capture level still applies. The default level is INFO. `--debug`
overrides the specified level. If a level is invalid, the command logs
a warning and uses INFO for the message.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/log/