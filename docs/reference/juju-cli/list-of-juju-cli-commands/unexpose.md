(command-juju-unexpose)=
# `juju unexpose`
> See also: [expose](#command-juju-expose)

## Summary
Removes exposure rules for an application.

## Usage
```text
juju unexpose [options] <application name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--endpoints` |  | Remove rules for this comma-delimited list of endpoints |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju unexpose apache2

To remove named rules while keeping any default rule:

    juju unexpose apache2 --endpoints www

    juju unexpose apache2 --endpoints www,logs


## Details

With no options, this clears the application's saved exposure rules.
On machine clouds, Juju uses these rules to manage access to open ports.

Use `--endpoints` to remove rules for a comma-delimited list of endpoints.
This keeps any separate default rule, which may then cover those endpoints.
Clear all rules and re-add the ones you want if you need to narrow the
default rule. Juju does not unexpose the controller application.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/