(command-juju-remove-ssh-key)=
# `juju remove-ssh-key`
> See also: [ssh-keys](#command-juju-ssh-keys), [add-ssh-key](#command-juju-add-ssh-key), [import-ssh-key](#command-juju-import-ssh-key)

## Summary
Removes a public SSH key (or keys) from a model.

## Usage
```text
juju remove-ssh-key [options] <ssh key id> ...
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

Remove keys matching the comment `ubuntu@ubuntu`:

    juju remove-ssh-key ubuntu@ubuntu

Remove a key by its SHA256 fingerprint:

    juju remove-ssh-key SHA256:KN5wJI+9sAnLyyZWwbfQzjr/EfcrTpsXHc/OSqkYFog

Remove keys matching either of two comments:

    juju remove-ssh-key bob@ubuntu carol@ubuntu


## Details

Pass each SHA256 fingerprint, key comment, or full public key as a separate
argument, quoting arguments that contain spaces. A comment removes every key of
yours in the model with that comment; to select a single key, use its
fingerprint from `juju ssh-keys` Unmatched identifiers are ignored without
error, and any reported error is written to standard error without a nonzero
exit status.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/ssh-key/