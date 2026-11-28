(command-juju-status)=
# `juju status`
> See also: [machines](#command-juju-machines), [show-model](#command-juju-show-model), [show-status-log](#command-juju-show-status-log), [storage](#command-juju-storage)

## Summary
Report the status of the model, its machines, applications and units.

## Usage
```text
juju status [options] [<selector> [...]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--color` | false | Use ANSI color codes in tabular output |
| `--format` | tabular | Specify output format (json&#x7c;line&#x7c;oneline&#x7c;short&#x7c;summary&#x7c;tabular&#x7c;yaml) |
| `--integrations` | false | Same as `--relations` |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-color` | false | Disable ANSI color codes in tabular output |
| `-o`, `--output` |  | Specify an output file |
| `--relations` | false | Show relations section in tabular output |
| `--retry-count` | 3 | Number of times to retry API failures |
| `--retry-delay` | 100ms | Time to wait between retry attempts |
| `--storage` | false | Show storage section in tabular output |
| `--utc` | false | Display timestamps in the UTC timezone |

## Examples

Report the status of units hosted on machine `0`:

    juju status 0

Report the status of the `mysql` application:

    juju status mysql

Report the status of the `mysql/0` unit:

    juju status mysql/0

Include information about storage and relations in output:

    juju status --storage --relations

Provide output as valid `JSON`:

    juju status --format=json


## Details

Report the model's status, optionally filtered by exact machine,
application, or unit names.

    juju status [<selector> [...]]

A unit match can include its principal, subordinates and host. An asterisk
marks a reported leader; absence of a mark need not mean there is no leader.
Subordinates appear under their principal. Unit rows on machine models show the
machine and public address; Kubernetes unit rows show the unit address.

Status is a snapshot. An empty match is not a readiness result. For a principal
in JSON, locate the unit by name in its application's units map and compare
workload-status.current with juju-status.current. Subordinate records are under
the principal's subordinates map.

### Altering the output format

The `--format` option allows you to specify how the status report is formatted.

- `--format=tabular` (default):
Displays an overview of the model. Use `--relations` to show the relations
section and `--storage` to show the storage section.
- `--format=line`, `--format=short`, `--format=oneline`:
Shows one line per unit with its workload and agent status, including its
public address and open ports when reported.
- `--format=summary`:
Shows subnets and ports in use, counts machines by agent status and units by
workload status, and lists local applications by name with exposure counts.
- `--format=json`, `--format=yaml`:
Provides information in a `JSON` or `YAML` format for programmatic use.

The relations table has no relation ID column. Application selectors can
match more than one pair. In JSON and YAML, look under each application for
endpoint lists, not a top-level relations table. For offer connections in
the offering model, use `juju offers`.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/status/