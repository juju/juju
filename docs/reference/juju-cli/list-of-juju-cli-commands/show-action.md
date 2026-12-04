(command-juju-show-action)=
# `juju show-action`
> See also: [actions](#command-juju-actions), [run](#command-juju-run)

## Summary
Shows detailed information about an action.

## Usage
```text
juju show-action [options] <application> <action>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju show-action postgresql backup


## Details

Pass the deployed application's name and the action name. The output shows
the description and top-level arguments with their types, descriptions and
any defaults. Use juju actions &lt;application&gt; --schema for the full schema.
If the application's charm does not define the action, the command exits unsuccessfully.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/action/