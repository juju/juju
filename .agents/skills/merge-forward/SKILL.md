---
name: merge-forward
description: "Perform a Juju merge-forward between two repository branches using the standard workflow: verify repo state, fetch both branches, create a merge branch from the target tip, merge the source branch, identify conflict-causing PRs on both sides, optionally resolve conflicts, and prepare the PR description. Use when asked to \"merge forward\", \"merge X into Y\", or \"do a merge-forward from X to Y\" in the juju repository."
---

# Merge Forward

Juju has multiple versions in concurrent development, each on its own
branch. Fixes target the lowest relevant version and are later merged
forward into every later version: 4.0 into 4.1, 4.1 into main. The
canonical procedure is: sync both branches, create a merge branch off
the target tip, merge the source, resolve conflicts, push the merge
branch, and open a PR listing the included patches and any conflicts
encountered. This skill automates that procedure.

Parse `SOURCE` and `TARGET` branch names from the request. If either is
missing, stop and report the error.

## Unattended Operation

This skill runs unattended: there is no user to answer questions. Never ask
for confirmation at any step and never wait for input. Decide, continue, and
record anything that needs human review in the PR description.

## Pre-flight Checks

Run these checks and stop with a clear error if any fails.

### Clean Working Tree

Run:

```bash
git status --porcelain
```

If the output is non-empty, stop and output which files are modified or
staged so they can be stashed or committed before proceeding.

### Upstream Remote

Run:

```bash
git remote get-url upstream
```

The URL must contain `github.com/juju/juju`. If the remote is missing or
points elsewhere, stop and explain.

### Branch Existence

Run:

```bash
git ls-remote --heads upstream SOURCE
git ls-remote --heads upstream TARGET
```

If either returns empty, stop and name which branch was not found.

## Fetch Both Branches

Fetch only. Do not touch any local branch.

```bash
git fetch upstream SOURCE
git fetch upstream TARGET
```

After fetching, report the tip SHAs:

```bash
git rev-parse --short upstream/SOURCE
git rev-parse --short upstream/TARGET
```

## Fail On Workflow File Changes

The merge-forward GitHub App token has no `workflows` permission, so
GitHub rejects any push that changes files under `.github/workflows/`.
After fetching and before creating the merge branch, check whether the
source branch changes workflow files:

```bash
git diff --name-only upstream/TARGET...upstream/SOURCE -- .github/workflows/
```

If the output is non-empty, stop and fail the run with a clear error:

```text
error: the merge changes .github/workflows/ (<list of files>) and the
merge-forward GitHub App token has no workflows permission to push
those changes. A developer must perform this merge-forward manually
from their own fork.
```

Never merge anyway, never exclude the workflow changes, and never keep
the target side to avoid them: merging produces a branch the bot cannot
publish, and excluding the changes silently drops source-branch work.

Precedent: PR #24010 kept the target's workflow files instead of
merging the source's `actions/setup-go` bump across 16 workflows,
because the App token cannot push workflow changes. That silently
dropped a source-branch change from the merge.

## Create The Merge Branch

Branch off the target tip, not the current `HEAD`.

```bash
MERGE_BRANCH="merge/SOURCE-TARGET-$(date +%Y%m%d-%H%M%S)"
git checkout -b "$MERGE_BRANCH" upstream/TARGET
```

The timestamp makes the branch name unique per run, so a new PR can be
opened the same day once the previous one is merged or closed. Never
reuse an existing branch name.

Confirm with the output:
`Created branch $MERGE_BRANCH from upstream/TARGET (<sha>)`.

## Execute The Merge

Start the merge without committing it. This leaves time to run the same SQL
lint check as CI and fix any failures before creating the merge commit:

```bash
git merge --no-commit --no-ff upstream/SOURCE
```

- Exit `0`: continue to pre-commit cleanup and validation.
- Non-zero: continue to conflict handling.

After an exit of `0`, verify that Git created merge state rather than relying
on human-readable command output:

```bash
if ! git rev-parse -q --verify MERGE_HEAD >/dev/null; then
  echo "SOURCE is already fully merged into TARGET"
  exit 0
fi
```

If there is no `MERGE_HEAD`, stop and report that there is nothing to merge;
do not run cleanup, lint, or create a commit.

## Handle Conflicts

### List Conflicted Files

Run:

```bash
git diff --name-only --diff-filter=U
```

Output the conflicted file list.

### Identify Responsible PRs Per File

Compute the merge-base once:

```bash
MERGE_BASE=$(git merge-base upstream/TARGET upstream/SOURCE)
```

For each conflicted file `FILE`, run:

```bash
git log "$MERGE_BASE..upstream/SOURCE" --merges --oneline -- FILE
git log "$MERGE_BASE..upstream/TARGET" --merges --oneline -- FILE
```

If either query returns no merge commits, fall back to all commits:

```bash
git log "$MERGE_BASE..upstream/SOURCE" --oneline -- FILE
git log "$MERGE_BASE..upstream/TARGET" --oneline -- FILE
```

Report per file:

```text
Conflicts:
  FILE
    Source (SOURCE) PRs: #XXXXX, #YYYYY, ...
    Target (TARGET) PRs: #AAAAA, #BBBBB, ...
```

### Resolve Without Asking

Do not ask whether to resolve the conflicts. Attempt to resolve every
conflicted file yourself and continue.

### Resolve Each Conflict

For each conflicted file:

1. Read the full conflicted file.
2. Read each side:

   ```bash
   git show upstream/SOURCE:FILE
   git show upstream/TARGET:FILE
   ```

3. Read both diffs from the merge-base:

   ```bash
   git diff "$MERGE_BASE" upstream/SOURCE -- FILE
   git diff "$MERGE_BASE" upstream/TARGET -- FILE
   ```

4. Apply a resolution that preserves both changes where possible. Check [Known
   conflicts](#known-conflicts) section before applying a resolution.
5. If the changes are genuinely incompatible, keep both sides of the
   hunk (a union) rather than dropping one side. Never silently take only
   the TARGET side: development happens on prior versions too. Mark the
   file as an incompatible merge in the PR description and record a risk
   and confidence score for the resolution there.
6. Remove all conflict markers and check with `git diff --check $FILE` and
   stage the file:

   ```bash
   git diff --check FILE
   git add FILE
   ```

After all files are resolved, do not run `git merge --continue`, because it
would create the merge commit before linting. Leave every resolution staged
and continue to pre-commit cleanup and validation.

## Pre-Commit Cleanup And Validation

Before creating the merge commit, remove the stale schema DDL snapshot files
carried over from the source series; they are regenerated per release and
must not accumulate on the target branch. Series before 4.2 keep them in
`domain/schema/controller` and `domain/schema/model`; Git may carry them into
`domain/schema/dqlite`, so clean both locations:

```bash
rm -f domain/schema/{,dqlite/}controller/SOURCE.*.ddl
rm -f domain/schema/{,dqlite/}model/SOURCE.*.ddl
```

For example, for SOURCE=4.0:

```bash
rm -f domain/schema/{,dqlite/}controller/4.0.*.ddl
rm -f domain/schema/{,dqlite/}model/4.0.*.ddl
```

Stage the removals, then inspect the SQL job in
`.github/workflows/static-analysis.yml`. Install the SQLFluff version specified
by its `Install SQLFluff` step and run the command from its `Lint SQL` step.

```bash
git add -u domain/schema/controller domain/schema/model
sqlfluff lint --config .github/.sqlfluff domain/schema/**/sql/*.sql
```

If SQLFluff reports errors, fix every one before committing, including errors
in SQL files not directly changed by the merge. CI checks the complete schema
SQL tree, so documenting a remaining error does not make the check pass. From
SQLFluff 3.0 onward `sqlfluff fix` applies fixes without prompting and has no
dry-run mode, so inspect every resulting edit immediately. Revert unsafe
automatic edits and correct those errors manually:

```bash
sqlfluff fix --config .github/.sqlfluff domain/schema/**/sql/*.sql
git diff
git diff --check
sqlfluff lint --config .github/.sqlfluff domain/schema/**/sql/*.sql
```

Repeat the fix, inspection, and lint steps until SQLFluff exits successfully.
Do not create a commit while lint errors remain. Stage only the stale DDL
removals, conflict resolutions, and SQL lint fixes required for the merged
tree to pass CI.

For every lint-driven edit, record the file, the reported rule, and a concise
explanation of what changed and why it preserves the SQL's behaviour. This
detail is mandatory in the PR description; never summarise it only as
"fixed lint". If no lint fixes were required, record that explicitly.

### Regenerate Generated Code

The merge changes the inputs of the code generators: schema DDL (new
columns and tables arriving from the source branch, PATCH files folded
into the base DDL), export payload versions, and vendored types.
Generated files committed on the merge branch must match the merged
inputs exactly. CI's "Check Generated Mocks" job
(`.github/workflows/gen.yml`) runs every `//go:generate` directive
over the merged tree and fails the pull request when any generated
file differs; the "Check Tests Passed" gate then fails the pull
request on top of it.

Before creating the merge commit, run the generators whose inputs the
merge can touch:

```bash
go generate ./generate/recovery
go generate ./generate/export
go generate ./generate/modelimport
```

- `generate/recovery` rewrites `domain/recovery/*_gen.go`,
  `domain/recovery/service/*_decode_gen.go` and
  `domain/recovery/state/*_gen.go` from
  `schema.{Controller,Model}DDLForVersion(version.Current)`: any
  schema change arriving with the merge stales them.
- `generate/export` rewrites the export types, state, service and
  transform scaffolding: run it whenever the merge touches
  `domain/export` or bumps a payload version.
- `generate/modelimport` rewrites `domain/modelimport/registered.go`.

To catch anything those three miss, run the same sweep CI runs and
expect an unchanged tree afterwards:

```bash
git grep -l -e '//go:generate' -- '*.go' \
  | xargs -n 1 -P 8 -I% sh -c 'go generate "$(realpath %)"'
git status --porcelain
```

If regeneration modified or created any file, stage it with the rest of
the merge, run the tests of the regenerated packages (for example
`go test -race ./domain/recovery/...`), and record every regenerated
file in the PR description ("Generated code" below). Never create a
merge commit whose generated files differ from what the generators
produce from the merged tree.

Precedent: PR #24006 folded the `token` column of
`machine_agent_presence` and `unit_agent_presence` into the 4.1 base
DDL while resolving conflicts, but did not regenerate the recovery
files; CI failed on `domain/recovery/state/model_gen.go` and the
"Check Tests Passed" gate failed the pull request.

Once validation passes, stage any remaining lint fixes and create the merge
commit without opening an editor:

```bash
git add -u domain/schema/controller domain/schema/model
GIT_EDITOR=true git commit -m "chore: merge SOURCE into TARGET"
```

## Generate The PR Description

### List Included PRs

Run:

```bash
git log upstream/TARGET..HEAD --merges --oneline \
  | grep "pull request" \
  | sed 's/.*Merge pull request //' \
  | sed -r 's/from (.*)\/.*/@\1/'
```

This produces lines like `#22345 @username`.

Optionally enrich each PR with title and author:

```bash
gh pr view NUMBER --repo juju/juju --json title,author \
  --jq '"\(.title) — @\(.author.login)"'
```

### Output The PR Description

Output the following. Do not post it anywhere automatically.

```text
## Summary

Merge-forward: SOURCE → TARGET

### Automation

- CI run: $GITHUB_RUN_URL
- Model: $OPENCODE_MODEL

### Included PRs

- #XXXXX @author — <title>
- #YYYYY @author — <title>
...

### Conflicts resolved

No conflicts — clean merge.

### SQL lint

CI's SQL lint command passes.

- No SQL lint fixes were required.

### Generated code

CI's generated-code check passes.

- No regeneration was required.
```

The Automation section is the audit trail. Populate `GITHUB_RUN_URL` and
`OPENCODE_MODEL` from the environment in CI runs; omit the section in
interactive runs where they are unset.

If pre-commit cleanup removed stale DDL snapshot files, add a
`### Schema DDL cleanup` section before `### SQL lint`, listing every removed
file by name:

```text
### Schema DDL cleanup

- Removed `domain/schema/controller/4.0.14-controller-release.ddl`
- Removed `domain/schema/model/4.0.9-model-release.ddl`
```

Omit the section when no files were removed.

If conflicts were resolved, replace that section with:

```text
- `FILE`
  - Source (#SOURCE-PR) vs Target (#TARGET-PR)
  - Resolution: <one-line description>
  - Risk: low | medium | high — <short reason>
  - Confidence: low | medium | high — <short reason>
```

Use only `low`, `medium`, or `high` for risk and confidence so reviewers
can compare resolutions consistently.

If lint fixes were required, replace the final SQL lint bullet with one entry
per changed file. List every SQLFluff rule that prompted the edit,
comma-separated when there are several, and describe the concrete change and
why it does not alter behaviour:

```text
- `path/to/schema.sql` (`RULE1`, `RULE2`)
  - Change: <specific formatting or structural change>
  - Behaviour: <why query or schema semantics are unchanged>
```

If regeneration changed any generated file, replace the generated-code
bullet with one entry per file: the generator that produced it, the
merged input that staled it (schema change, export version bump), and
the package tests that were run:

```text
- `domain/recovery/state/model_gen.go`
  - Generator: `go generate ./generate/recovery`
  - Staled by: `token` column folded into `machine_agent_presence` and
    `unit_agent_presence` in the base DDL
  - Tests: `go test -race ./domain/recovery/...`
```

## Publish The Merge

### Interactive

Do not push automatically. Output:

```text
Branch $MERGE_BRANCH is ready. To open the PR:

  git push origin $MERGE_BRANCH

Then open a pull request from $MERGE_BRANCH → TARGET on GitHub.
```

### CI (e.g. `GITHUB_ACTIONS` is set)

There is no user to hand off to. Publish the merge yourself:

1. Publish the merge with GitHub's signature. Do not stop at `git push`:
   pushed commits are unsigned, and branch protection rejects unsigned
   commits.

   `git push` already uploads every local object; only the commit
   objects it creates are unsigned. GitHub signs commits it creates
   itself when the request is authenticated as the App and no `author`,
   `committer` or `signature` is supplied. So push first, then recreate
   the pushed history through the commits API on the same trees, and
   move the branch to the signed result. Run this as one shell
   invocation:

   ```bash
   set -euo pipefail
   REPO=${GH_REPO:-juju/juju}
   git push upstream "$MERGE_BRANCH"
   # After the push, any failure must delete the pushed branch rather
   # than leave unsigned history on the remote.
   cleanup() {
     local status=$?
     if [ $status -ne 0 ]; then
       gh api --method DELETE "repos/$REPO/git/refs/heads/$MERGE_BRANCH" \
         >/dev/null 2>&1 || true
     fi
     exit $status
   }
   trap cleanup EXIT
   PARENT=$(git rev-parse upstream/TARGET)
   FIRST=""
   for COMMIT in $(git rev-list --first-parent --reverse "$PARENT..HEAD"); do
     if [ -z "$FIRST" ]; then
       FIRST=$COMMIT
       # The first recreated commit must sit on the exact target tip.
       if [ "$(git rev-parse "$COMMIT^")" != "$PARENT" ]; then
         echo "First commit $COMMIT is not based on upstream/TARGET ($PARENT)" >&2
         exit 1
       fi
     fi
     ARGS=(-f "message=$(git log -1 --format=%B "$COMMIT")"
           -f "tree=$(git rev-parse "$COMMIT^{tree}")"
           -f "parents[]=$PARENT")
     # Keep any extra parents, e.g. the source branch of the merge commit.
     for P in $(git rev-parse "$COMMIT^@" | tail -n +2); do
       ARGS+=(-f "parents[]=$P")
     done
     PARENT=$(gh api --method POST "repos/$REPO/git/commits" "${ARGS[@]}" \
       --jq 'if .verification.verified then .sha else error("unsigned") end')
   done
   # Move the pushed branch to the signed history.
   gh api --method PATCH "repos/$REPO/git/refs/heads/$MERGE_BRANCH" \
     -f sha="$PARENT" -F force=true
   trap - EXIT
   ```

   If any command fails, the trap deletes the pushed `merge/*` branch and
   reports the error. Never leave the branch pointing at an unsigned
   commit.

2. Open the pull request, using the PR description above as the body:

   ```bash
   gh pr create --base TARGET --head "$MERGE_BRANCH" \
     --title "chore: merge SOURCE into TARGET" --body-file BODY_FILE
   ```

3. Assign up to 3 unique reviewers, chosen by their involvement in the
   merge. Aim for at least 2 when enough eligible candidates exist, but
   continue if fewer than 2 can be assigned.

   GitHub may auto-request reviewers (e.g. from CODEOWNERS) when the PR
   is created. Remove all of them first, so only the reviewers chosen
   below remain:

   ```bash
   PR_NUMBER=$(gh pr view PR_URL --json number --jq .number)

   AUTO_REVIEWERS=$(gh api \
     "repos/juju/juju/pulls/$PR_NUMBER/requested_reviewers")
   mapfile -t AUTO_USERS < <(
     jq -r '.users[].login' <<< "$AUTO_REVIEWERS"
   )
   mapfile -t AUTO_TEAMS < <(
     jq -r '.teams[].slug' <<< "$AUTO_REVIEWERS"
   )

   args=()
   for login in ${AUTO_USERS[@]+"${AUTO_USERS[@]}"}; do
     args+=(-f "reviewers[]=$login")
   done
   for slug in ${AUTO_TEAMS[@]+"${AUTO_TEAMS[@]}"}; do
     args+=(-f "team_reviewers[]=$slug")
   done
   if ((${#args[@]})); then
     gh api "repos/juju/juju/pulls/$PR_NUMBER/requested_reviewers" \
       --method DELETE "${args[@]}"
   fi
   ```

   Build an ordered candidate list as follows:

   - First, add authors of the PRs that caused conflicts, ordered by how
     many conflicted files their PRs touch.
   - Then inspect every included PR and add its author. Rank these
     remaining authors by the sum of additions and deletions across all
     their included PRs, highest first:

     ```bash
     gh pr view NUMBER --repo juju/juju \
       --json author,additions,deletions \
       --jq '"\(.author.login) \(.additions + .deletions)"'
     ```

   Deduplicate candidates by login while preserving that order. Determine
   the new PR author, then exclude it along with bot accounts (logins ending
   in `[bot]`):

   ```bash
   PR_AUTHOR=$(gh pr view PR_URL --json author --jq .author.login)
   ```

   Request candidates one at a time against the URL printed by
   `gh pr create`. Continue down the list until 3 reviewers have been
   assigned or no candidates remain. If GitHub rejects a candidate, for
   example because they are not a collaborator, continue with the next
   candidate.

   ```bash
   gh pr edit PR_URL --add-reviewer LOGIN
   ```

   Finally, query GitHub and list the reviewers that were actually
   requested, rather than relying on command output:

   ```bash
   gh pr view PR_URL --json reviewRequests \
     --jq '.reviewRequests[].login'
   ```

Never update SOURCE or TARGET directly. The only refs that may be created
are `merge/SOURCE-TARGET-YYYYMMDD-HHMMSS` branches. Do not commit or stage
anything unrelated to the merge. When using the GitHub commits API, never
supply custom `author`, `committer`, or `signature` fields; doing so prevents
GitHub from signing the App's commits automatically.

## Feedback Loop

This skill drives unattended merges, so it must stay honest about what
happens in runs:

- If the agent detects a bad resolution, stale instruction, or failing
  command during the run, it records the finding in the merge PR
  description. It must not edit this skill from the merge branch.
- If reviewers or CI detect a problem afterwards, a human records it on
  the merge PR and follows up with a change to this skill, so the next
  run does not repeat the failure.

A broken merge must never become a recurring manual repair: fix the skill
instead.

## Conventions

- Merge branch name: `merge/SOURCE-TARGET-YYYYMMDD-HHMMSS` (unique per
  run, so a new PR can be opened the same day once the previous one is
  merged or closed)
- Merge commit message: `chore: merge SOURCE into TARGET`
- `upstream` remote: `github.com/juju/juju`
- A merge that would change `.github/workflows/` fails the run: the
  App token has no `workflows` permission, so a developer performs
  that merge-forward manually from their fork
- Reviewers: up to 3, preferably at least 2 when enough eligible
  candidates exist, chosen by merge involvement (authors of
  conflict-causing PRs first, then authors of the largest changes);
  reviewers auto-assigned by GitHub are removed first
- The workflow deletes a pair's `merge/*` branches once all their PRs
  are merged or closed, or when no PR exists

## Known conflicts

Some conflict areas have a prescribed resolution, or a known limit on how
well a merge can be verified locally. Resolve them according to the
subsections below rather than the union default.

### Conflicts between 4.1 and main

- `jujuagentd` was split into two: on 4.1 it is a single binary running
  both the controller and the machine agent role; on main `jujud` is the
  controller application (delivered and run as a snap) and `jujuagentd`
  is the machine agent only. A conflict in this area means the 4.1
  change touches the controller role: it must be re-homed into `jujud`
  on main, not merged or union-merged into the main-side files.
- Commands that belong to the controller role moved from `jujuagentd`
  to `jujud` on main: `recover-state`, `safemode` and `dbrepl` now live
  in `cmd/jujud/agent/`. Port 4.1-side changes to these commands into
  their `jujud` counterparts and keep the old `cmd/jujuagentd/agent/`
  files deleted or unchanged. Recovery (`recover-state`) is especially
  problematic: the bootstrap process itself changed on main —
  controller setup runs through `jujud init` and the snap bootstrap
  flow — so recovery changes on 4.1 must be re-homed to the new
  bootstrap flow, not applied to the files they were written against.
- A conflict that might be affected by that bootstrap change — the
  binary split, snap confinement, recovery or anything else in the
  controller startup path — cannot be fully verified on the merge
  branch: unit tests do not exercise the snap flow. Mark such a
  resolution as low confidence in the PR description and name the
  affected area, so reviewers know the change needs the manual
  bootstrap and recovery QA on a real controller.
