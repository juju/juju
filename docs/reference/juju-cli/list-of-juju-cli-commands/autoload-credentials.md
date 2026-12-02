(command-juju-autoload-credentials)=
# `juju autoload-credentials`
> See also: [add-credential](#command-juju-add-credential), [credentials](#command-juju-credentials), [default-credential](#command-juju-default-credential), [remove-credential](#command-juju-remove-credential)

## Summary
Attempts to automatically detect and add credentials for a cloud.

## Usage
```text
juju autoload-credentials [options] [<cloud-type>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--client` | false | Client operation |

## Examples

    juju autoload-credentials
    juju autoload-credentials --client
    juju autoload-credentials --controller mycontroller
    juju autoload-credentials --client --controller mycontroller
    juju autoload-credentials ec2


## Details
The command searches well known, cloud-specific locations on this client.
If credential information is found, it is presented to the user
in a series of prompts to facilitate interactive addition and upload.
An alternative to this command is `juju add-credential`.
To search a single provider, pass its provider type (such as `ec2` or `gce`),
not a cloud name; an unknown provider type reports no credentials found.

After validating the contents, credentials are added to
this Juju client if `--client` is specified, replacing any existing local
credential with the same name.

To upload credentials to a controller, use `--controller` option. Selected
credentials are uploaded when you enter `q` to finish, replacing any existing
controller credential with the same name.

Common discovery sources include:

- EC2
  - Credentials and regions:
    - `$HOME/.aws/credentials` and `$HOME/.aws/config`.
    - Environment variables: `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`.

- GCE
  - Credentials:
    - A JSON file whose path is specified by the
       `GOOGLE_APPLICATION_CREDENTIALS` environment variable.
    - `$HOME/.config/gcloud/application_default_credentials.json`.
       Default region is specified by the `CLOUDSDK_COMPUTE_REGION` environment
       variable.

- OpenStack
  - Credentials:
    - `$HOME/.novarc`.
    - Environment variables, including `OS_USERNAME`, `OS_PASSWORD`,
      `OS_TENANT_NAME`, `OS_PROJECT_NAME`, `OS_DOMAIN_NAME`, `OS_TRUST_ID`.

- LXD
  - Credentials:
    - The local LXD socket and LXC configuration, including `$HOME/.config/lxc/config.yml`.