(command-juju-register)=
# `juju register`
> See also: [add-user](#command-juju-add-user), [change-user-password](#command-juju-change-user-password), [unregister](#command-juju-unregister)

## Summary
Registers a controller.

## Usage
```text
juju register [options] <registration string>|<controller host name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--replace` | false | Replace a saved controller entry under its local name |

## Examples

    juju register MFATA3JvZDAnExMxMDQuMTU0LjQyLjQ0OjE3MDcwExAxMC4xMjguMC4yOjE3MDcwBCBEFCaXerhNImkKKabuX5ULWf2Bp4AzPNJEbXVWgraLrAA=

    juju register --replace MFATA3JvZDAnExMxMDQuMTU0LjQyLjQ0OjE3MDcwExAxMC4xMjguMC4yOjE3MDcwBCBEFCaXerhNImkKKabuX5ULWf2Bp4AzPNJEbXVWgraLrAA=

    juju register public-controller.example.com


## Details

The register command adds details of a controller to the local system,
either from a registration string issued by `juju add-user` or
`juju change-user-password --reset`, or from the DNS host name of a
public controller.

With a registration string, you are prompted to set a password. The
controller consumes the registration string as soon as it accepts the
password, before the client saves the controller locally.

Use `--replace` to overwrite the saved controller details for a local
controller name (a UUID match under a different local name is rejected).
If the controller or its endpoint address is already saved with an active
login on this client, run `juju logout` first; otherwise the update fails,
even if the controller already consumed the registration string.

For a public controller host name, follow the authentication prompts. The
CLI uses port 443 unless a port is specified. If the public host name is
already saved on this client, use `juju login -c <name>` instead.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/