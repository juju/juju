(command-juju-add-generation)=
# `juju add-generation`
## Summary
Add a new generation to the model.

## Usage
```text
juju add-generation [options] <name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

Add a new generation with the specified name:

    juju add-generation mygen

Add a new generation to a specific model:

    juju add-generation mygen -m mymodel


## Details

Add a new in-flight generation to the model.