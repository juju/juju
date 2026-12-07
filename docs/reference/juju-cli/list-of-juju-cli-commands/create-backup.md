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

Save a backup with a specific filename:

    juju create-backup --filename production.tar.gz


## Details

This command requests that Juju creates a backup of its state.
You may provide a note to associate with the backup.

Creating a backup requires controller superuser access. The model
selected with `-m` identifies the controller to back up, not a single
model to back up.

The controller creates the archive and streams it to the local machine in
the same request. The archive is verified against the recorded checksum
before the download is considered complete. On a checksum mismatch, the
client tries to rename the corrupt archive with a ".corrupt" suffix for
inspection. If the checksum format is unsupported or the transfer is
interrupted, the client tries to remove the unverified local file. Re-run
the command to create the backup again.

Once the archive is verified and saved, the backup summary is written
beside it as an unsigned YAML assertion file. The archive's ".tar.gz"
or ".tgz" suffix is replaced with ".assert"; for other filenames,
".assert" is appended. The assertion records the archive's SHA-256
checksum together with the backup metadata. On success the command
reports both filenames on stderr, unless --quiet is specified.
The assertion is published by replacing its destination only after writing
and closing a temporary file successfully. If publication fails, the verified
archive and any existing assertion are kept.

Recovering a controller from a backup needs both files, the archive
and its assertion: see "juju recover &lt;backup-file&gt; &lt;assertion-file&gt;".

The model config attribute `backup-dir` only serves as scratch space
during backup creation.

If another creation is running, retry after it finishes.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/#backing-up-a-controller