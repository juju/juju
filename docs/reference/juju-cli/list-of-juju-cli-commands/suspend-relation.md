(command-juju-suspend-relation)=
# `juju suspend-relation`
> See also: [integrate](#command-juju-integrate), [offers](#command-juju-offers), [remove-relation](#command-juju-remove-relation), [resume-relation](#command-juju-resume-relation)

## Summary
Suspends a relation to an application offer.

## Usage
```text
juju suspend-relation [options] <relation-id> [<relation-id> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--message` |  | Reason for suspension |

## Examples

    juju suspend-relation 123
    juju suspend-relation 123 --message "reason for suspending"
    juju suspend-relation 123 456 --message "reason for suspending"


## Details

Request suspension of a cross-model relation. Give one numeric ID per
argument, from the model you address. Use `juju offers` in the offering
model or `juju show-unit` in the consuming model.

Use `--message` to record the reason. Repeating a suspension does not replace
it. Success does not wait for units to finish leaving. If the command reports
an error for a batch, check each connection before retrying.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/