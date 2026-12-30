(command-juju-show-unit)=
# `juju show-unit`
> See also: [add-unit](#command-juju-add-unit), [remove-unit](#command-juju-remove-unit)

## Summary
Display details of one or more named units.

## Usage
```text
juju show-unit [options] <unit name> [...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--app` | false | Skip populating unit entries in relation details |
| `--endpoint` |  | Filter relation details by local endpoint |
| `--format` | yaml | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--related-unit` |  | Filter relation unit entries by related unit name |

## Examples

Inspect mysql/0:

    juju show-unit mysql/0

To show information about multiple units:

    juju show-unit mysql/0 wordpress/1

Show relation settings for applications without populating unit entries:

    juju show-unit mysql/0 --app

Select the local db endpoint in the mysql/0 report:

    juju show-unit mysql/0 --endpoint db

Filter related unit entries to wordpress/2 in the mysql/0 report:

    juju show-unit mysql/0 --related-unit wordpress/2


## Details

Supply one or more numbered unit names as separate arguments. The default YAML
report is keyed by unit name; use `--format json` for JSON. If any lookup fails,
the command does not print partial results. The charm URL is the application
charm, not necessarily the revision running on the unit.

Relation filters affect only the relation part of the report. `--endpoint` selects
a local endpoint. `--related-unit` narrows unit entries without filtering out
application settings. `--app` skips populating unit entries even if
`--related-unit` is set. An unpopulated `local-unit` in JSON is not proof
that the unit is out of scope.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/