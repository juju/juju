(command-juju-create-backup)=
# `juju create-backup`
## Summary
Create a backup.

## Usage
```text
juju create-backup [options] [<notes>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--filename` | juju-backup-&lt;date&gt;-&lt;time&gt;.tar.gz | Download to this file |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju create-backup


## Details

Creating a backup requires controller superuser access. The model selected
with `-m` determines which controller the client connects to, not
what gets backed up: the archive includes the controller database and every
model database on that controller.

You may provide a note to associate with the backup.

The command saves the archive locally; there is no separate download.
The client verifies the archive against the recorded checksum. On a
mismatch, it tries to rename the corrupt file with a ".corrupt" suffix.
If the transfer is interrupted or the checksum format is unsupported,
the client tries to remove the unverified local file. Do not use any
file left by a failed download; run the command again for a new backup.

Once the archive is verified and saved, the backup summary is written
beside it as an unsigned YAML assertion file. The archive's ".tar.gz"
or ".tgz" suffix is replaced with ".assert"; for other filenames,
".assert" is appended. The assertion records the archive's SHA-256
checksum together with the backup metadata. On success the command
reports both filenames on stderr, unless `--quiet` is specified.
The assertion is published by replacing its destination only after writing
and closing a temporary file successfully. If publication fails, the verified
archive and any existing assertion are kept.

Recovering a controller from a backup needs both files, the archive
and its assertion: see "juju recover &lt;backup-file&gt; &lt;assertion-file&gt;".

If another archive is being created, wait for that creation to finish
before retrying.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/#backing-up-a-controller