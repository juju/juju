(command-juju-resources)=
# `juju resources`
> See also: [attach-resource](#command-juju-attach-resource), [charm-resources](#command-juju-charm-resources)

**Aliases:** list-resources

## Summary
Show the resources for an application or unit.

## Usage
```text
juju resources [options] <application or unit>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--details` | false | Compare selected resources with recorded unit versions. |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |

## Examples

To list resources for an application:

	juju resources mysql

To list resources for a unit:

	juju resources mysql/0

To compare the recorded resource versions for mysql/0 with the application's selections:

	juju resources mysql/0 --details


## Details

Pass an application name to list its resource selections and any different
Charmhub revisions Juju has recorded for its Charmhub-sourced resources.
Use `--details` to compare the selections with recorded unit versions.
Pass a unit name to show the recorded versions for that unit only.
Application resources with no recorded version for that unit can still appear.

Further reading: https://canonical.com/juju/docs/juju-cli/latest/reference/resource-charm/