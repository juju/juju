(command-juju-add-credential)=
# `juju add-credential`
> See also: [credentials](#command-juju-credentials), [remove-credential](#command-juju-remove-credential), [update-credential](#command-juju-update-credential), [default-credential](#command-juju-default-credential), [default-region](#command-juju-default-region), [autoload-credentials](#command-juju-autoload-credentials)

## Summary
Adds cloud credentials to this client, a controller, or both.

## Usage
```text
juju add-credential [options] <cloud name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |
| `-f`, `--file` |  | The YAML file containing credentials to add |
| `--region` |  | Cloud region to use when preparing the credential |

## Examples

    juju add-credential google
    juju add-credential google --client
    juju add-credential google -c mycontroller
    juju add-credential aws -f ~/credentials.yaml -c mycontroller
    juju add-credential aws -f ~/credentials.yaml
    juju add-credential aws -f ~/credentials.yaml --client


## Details

When called with only the `<cloud name>` argument, `juju add-credential` prompts
interactively to add a credential specific to the cloud provider.

Use `-f <credentials.yaml>` (`--file`) to read credential entries for the
named cloud from a YAML file. For non-interactive import, also specify
`--client`, `--controller`, or both.

A credentials file maps cloud names to named entries:

    credentials:
      aws:
        <credential-name>:
          auth-type: access-key
          access-key: <key>
          secret-key: <key>
      azure:
        <credential-name>:
          auth-type: service-principal-secret
          application-id: <uuid>
          application-password: <password>
          subscription-id: <uuid>
      google:
        <credential-name>:
          auth-type: oauth2
          project-id: <project-id>
          private-key: <private-key>
          client-email: <email>
          client-id: <client-id>

The `<credential-name>` must be unique within each `<cloud-name>`.
The format is cloud-specific. In interactive mode Juju prompts for the
attributes for the selected cloud.

If you are setting up Juju for the first time, consider running
`juju autoload-credentials`. This may allow you to skip adding
credentials manually.

This command does not set default regions nor default credentials for the
cloud. The commands `juju default-region` and `juju default-credential`
provide that functionality.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/credential/