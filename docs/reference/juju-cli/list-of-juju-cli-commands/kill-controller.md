(command-juju-kill-controller)=
# `juju kill-controller`
> See also: [destroy-controller](#command-juju-destroy-controller), [unregister](#command-juju-unregister)

## Summary
Attempt forcible removal of a Juju controller.

## Usage
```text
juju kill-controller [options] <controller name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--no-prompt` | false | Do not ask for confirmation |
| `-t`, `--timeout` | 5m0s | Time to wait without progress before attempting direct cleanup |

## Details

Use only as a last resort after orderly destruction fails. The destroy API
request includes all workload models and requests destruction of their
storage. There is no option to release storage.

Direct cloud cleanup is best effort and can leave resources behind,
especially if the controller is unreachable.

After an accepted API request, while the client can see remaining resources,
the timeout measures the period without observed progress (five minutes by
default). Observed progress resets it. Expiry can trigger best-effort direct
cleanup of workload models. Verify what remains in the clouds yourself.