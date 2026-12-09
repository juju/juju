(command-juju-subnets)=
# `juju subnets`
**Aliases:** list-subnets

## Summary
List subnets recorded in a model.

## Usage
```text
juju subnets [options] [--space <name>] [--zone <name>] [--format yaml|json] [--output <path>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-o`, `--output` |  | Specify an output file |
| `--space` |  | Filter results by space name |
| `--zone` |  | Filter results by zone name |

## Examples

To list the subnets recorded in the current model:

    juju subnets

To list subnets associated with a specific network space:

    juju subnets --space my-space

To list subnets associated with a specific availability zone:

    juju subnets --zone my-zone


## Details
The --space and --zone options filter the subnets returned for the selected
model. Use --model to select a different model.

Output is keyed by CIDR. If multiple subnets share a CIDR, the output shows
only one entry for that range. When no subnets match, the command prints a
message instead of a YAML or JSON document.

Like with other Juju commands, the output and its format can be changed
using the `--format` and `--output` (or `-o`) optional arguments. Supported
output formats include `yaml` (default) and `json`. To redirect the
output to a file, use `--output`.

Further reading:
    https://documentation.ubuntu.com/juju/latest/reference/subnet/