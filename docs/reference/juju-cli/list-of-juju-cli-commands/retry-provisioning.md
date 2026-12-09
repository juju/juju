(command-juju-retry-provisioning)=
# `juju retry-provisioning`
## Summary
Retries provisioning for failed machines.

## Usage
```text
juju retry-provisioning [options] [<machine-id> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--all` | false | Request a provisioning retry without naming individual machines |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples


	juju retry-provisioning 0

	juju retry-provisioning 0 1

	juju retry-provisioning --all


## Details

Ask Juju to try again when it failed to provision a machine's initial
cloud instance. Check machine status to follow the new attempt.

Pass one or more top-level machine IDs or use `--all` without IDs.
Neither form retries failed LXD container provisioning.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/