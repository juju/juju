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

When selectors are present, filter the report to exclude entities that do not
match.


### Altering the output format

The `--format` option allows you to specify how the status report is formatted.

- `--format=tabular` (default):
Displays information about all aspects of the model in a human-centric manner.
Omits some information by default.
Use the `--relations` and `--storage` options to display the relations and storage tables.
- `--format=line`, `--format=short`, `--format=oneline `:
Reports information from units. Includes their IP address, open ports and the status of the workload and agent.
- `--format=summary`:
Reports aggregated information about the model. Includes a description of subnets and ports that are in use,
the counts of applications, units, and machines by status code.
- `--format=json`, `--format=yaml`:
Provides information in a `JSON` or `YAML` format for programmatic use.

The relations table has no relation ID column. Application selectors can
match more than one pair. In JSON and YAML, look under each application for
endpoint lists, not a top-level relations table. For offer connections in
the offering model, use `juju offers`.