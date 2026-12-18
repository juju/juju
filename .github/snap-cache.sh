#!/bin/bash
# Controller-snap cache for the Smoke workflow's controller-snap job.
#
# Usage: .github/snap-cache.sh restore|save
#
# Caches the base jujud snap on the runner under
# ${XDG_CACHE_HOME:-$HOME/.cache}/jujud-snap-cache, keyed by SNAP_CACHE_SCOPE
# (set by the workflow: the PR number for PR runs, the commit sha otherwise),
# so re-runs and retries of the same PR fast-patch a snap saved by an earlier
# run instead of paying for a full snapcraft build, while other PRs and refs
# always build from scratch.
#
# The version-embedded filename guards against version bumps, and the
# fingerprint of snaps/jujud/ guards against a changed snap definition
# (different bundled libraries); on any mismatch restore restores nothing
# and save overwrites the cached entry.

set -euo pipefail

usage() {
    echo "usage: $0 restore|save" >&2
    exit 2
}

[ $# -eq 1 ] || usage

cache_root="${XDG_CACHE_HOME:-$HOME/.cache}/jujud-snap-cache"
: "${SNAP_CACHE_SCOPE:?SNAP_CACHE_SCOPE not set}"
cache_dir="${cache_root}/${SNAP_CACHE_SCOPE}"

version="$(sed -n 's/^version: *//p' snaps/jujud/snapcraft.yaml | tr -d '"')"
[ -n "$version" ] || {
    echo "could not determine the controller snap version from snaps/jujud/snapcraft.yaml" >&2
    exit 1
}

arch="$(go env GOARCH)"
snap="${cache_dir}/jujud_${version}_${arch}.snap"
fingerprint="$(find snaps/jujud -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum | cut -d' ' -f1)"

case $1 in
    restore)
        if [ -f "$snap" ] && [ -f "${snap}.fingerprint" ] &&
            [ "$(cat "${snap}.fingerprint")" = "$fingerprint" ]; then
            mkdir -p _build/snap _jujud-snap-patch
            cp -p "$snap" _build/snap/
            if [ -f "${snap}.sha256" ]; then
                cp "${snap}.sha256" _jujud-snap-patch/.jujud.sha256
            fi
            echo "Restored controller snap $(basename "$snap") built by an earlier run"
        else
            echo "No usable cached controller snap; running a full snapcraft build"
        fi
        ;;
    save)
        built="_build/snap/jujud_${version}_${arch}.snap"
        if [ ! -f "$built" ]; then
            echo "No controller snap built; nothing to cache"
            exit 0
        fi
        mkdir -p "$cache_dir"
        echo "$fingerprint" > "${snap}.fingerprint"
        tmp_snap="$(mktemp "${snap}.tmp.XXXXXX")"
        cp -p "$built" "$tmp_snap"
        mv -f "$tmp_snap" "$snap"
        if [ -f _jujud-snap-patch/.jujud.sha256 ]; then
            cp _jujud-snap-patch/.jujud.sha256 "${snap}.sha256"
        fi
        # Keep the cache bounded to the current version's files.
        find "$cache_dir" -maxdepth 1 -type f ! -name "jujud_${version}_${arch}*" -delete
        # Drop other PRs'/refs' scopes and leftovers from the old flat
        # layout, so the cache only ever holds this PR's snap.
        find "$cache_root" -mindepth 1 -maxdepth 1 ! -name "$SNAP_CACHE_SCOPE" -exec rm -rf -- {} +
        echo "Cached controller snap for future runs on this runner"
        ;;
    *)
        usage
        ;;
esac
