(hook-command-resource-get)=
# `resource-get`
## Summary
Gets the local path of a named charm resource.

## Usage
```text
resource-get [options] <resource name>
```

## Examples

    # resource-get software
    /var/lib/juju/agents/unit-resources-example-0/resources/software/software.zip


## Details

Run `resource-get <resource name>` in a charm hook to get a
unit-local pathname. For a file resource, the path points to the fetched
file. For an OCI image resource, the path points to a YAML file with image
details. The `registrypath` key contains the registry image reference.

Run the command whenever your hook needs the current resource, for example
during `install` and when handling `upgrade-charm`. Each call
looks up the resource again. A path saved from an earlier call does not
tell you whether the application has since selected different content.
The command prints the path, not the revision.

Further reading: https://canonical.com/juju/docs/juju-cli/latest/reference/resource-charm/