(command-juju-actions)=
# `juju actions`
> See also: [run](#command-juju-run), [show-action](#command-juju-show-action)

**Aliases:** list-actions

## Summary
List actions defined for an application.

## Usage
```text
juju actions [options] <application>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | default | Specify output format (default&#x7c;json&#x7c;tabular&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--schema` | false | Display the full action schema |

## Examples

    juju actions postgresql
    juju actions postgresql --format yaml
    juju actions postgresql --schema


## Details

Pass the deployed application's name. The default table shows action names
and descriptions; YAML and JSON return a name-to-description map. An
empty table is reported as no actions defined, not as a lookup failure.

Use --schema for the full parameter schemas. With --schema the default
format is YAML; JSON is also supported, but tabular output is not.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/action/