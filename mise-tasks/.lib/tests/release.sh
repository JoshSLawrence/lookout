#!/usr/bin/env bash
# Tests the release gate: the check of a release's tag, on a throwaway
# repository; what each job of the workflow waits for and may do; and the
# step that tags the images, with a fake docker. `mise run test:shell` runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
install_traps
require_cmd yq "Run 'mise install yq'."

root="$(project_root)"
workflow="$root/.github/workflows/release.yml"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work
failures=0

log_step "ci:release-tag"
# main has two commits, and a branch one more, which main hasn't.
repo="$work/repo"
throwaway_repository "$repo"
throwaway_git -C "$repo" commit --quiet --allow-empty --message second
throwaway_git -C "$repo" update-ref refs/remotes/origin/main HEAD
throwaway_git -C "$repo" tag older HEAD~1
throwaway_git -C "$repo" commit --quiet --allow-empty --message unmerged
throwaway_git -C "$repo" tag unmerged
ln -s "$root/mise-tasks" "$repo/mise-tasks"

# release_tag NAME WANT_STATUS PATTERN TAG COMMIT -> run the check as the
# workflow does, with COMMIT checked out, and check its status and output.
release_tag() {
  local output rc=0
  throwaway_git -C "$repo" checkout --quiet --detach "$5"
  output="$(
    trap - ERR
    MISE_PROJECT_ROOT="$repo" GITHUB_REF_NAME="$4" bash "$repo/mise-tasks/ci/release-tag" 2>&1
  )" || rc=$?
  expect "$1" "$2" "$rc"
  expect_match "and says so" "$3" "$output"
}
release_tag "main's newest commit passes" 0 "is on main" v1.2.3 origin/main
release_tag "an older one passes, as a pre-release" 0 "is on main" v1.2.3-rc.1 older
release_tag "a commit that isn't on main fails" 1 "isn't on main, so nothing was published. Delete the tag" v1.2.3 unmerged
release_tag "a tag that isn't a version fails" 1 "isn't a version" v1.2 origin/main
for tag in v01.2.3 v1.02.3 v1.2.03; do
  release_tag "a leading zero, $tag, fails" 1 "isn't a version" "$tag" origin/main
done
release_tag "a zero alone passes" 0 "is on main" v0.10.0 origin/main
throwaway_git -C "$repo" update-ref -d refs/remotes/origin/main
release_tag "without main's history, it fails" 1 "couldn't tell" v1.2.3 older

# Read exactly, so any change to them fails here, to be looked at.
log_step "The jobs in .github/workflows/release.yml"
expect "each waits for the ones before it, and only build and publish may write packages" \
  "tag needs=none permissions=none
ci needs=tag permissions=contents:read,pull-requests:read
build needs=ci permissions=contents:read,packages:write
scan needs=build permissions=contents:read,packages:read
publish needs=build,scan permissions=packages:write" \
  "$(yq '.jobs | to_entries | .[] | .key
    + " needs=" + ([.value.needs // "none"] | flatten | join(","))
    + " permissions=" + (.value.permissions // {"none": ""} | to_entries | map(.key + ":" + .value) | join(",") | sub(":$", ""))' "$workflow")"
expect "a job that sets no permissions may only read" "contents: read" "$(yq '.permissions' "$workflow")"
expect "no job has a condition or carries on past a failure, which would let it run after one failed" "" \
  "$(yq '.jobs[] | (.if, .continue-on-error, .steps[].continue-on-error) | select(. != null)' "$workflow")"
expect "ci is all of ci.yml" "./.github/workflows/ci.yml" "$(yq '.jobs.ci.uses' "$workflow")"
expect "tag's last step is the check of the tag" "bash mise-tasks/ci/release-tag" "$(yq '.jobs.tag.steps[-1].run' "$workflow")"
expect "scan's last step scans both images" "mise run audit:images \"\$SERVER\" \"\$WEB\"" "$(yq '.jobs.scan.steps[-1].run' "$workflow")"
for job in scan publish; do
  expect "$job gets each image by the digest build pushed" \
    "ghcr.io/joshslawrence/lookout-server@\${{ needs.build.outputs.server }} ghcr.io/joshslawrence/lookout-web@\${{ needs.build.outputs.web }}" \
    "$(job="$job" yq '.jobs[strenv(job)].steps[-1].env | .SERVER + " " + .WEB' "$workflow")"
done
expect "build pushes without a tag" "none type=image,name=ghcr.io/joshslawrence/lookout-\${{ matrix.image }},push-by-digest=true,name-canonical=true,push=true" \
  "$(yq '.jobs.build.steps[] | select(.id == "build") | (.with.tags // "none") + " " + .with.outputs' "$workflow")"

log_step "publish's step that tags the images"
mkdir "$work/bin"
# The fake logs each command, and fails one that matches FAKE_FAIL.
cat >"$work/bin/docker" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$FAKE_LOG"
[[ -z "${FAKE_FAIL:-}" || ! "$*" =~ $FAKE_FAIL ]]
FAKE
printf '#!/usr/bin/env bash\n' >"$work/bin/sleep"
chmod +x "$work/bin/docker" "$work/bin/sleep"
step="$(yq '.jobs.publish.steps[] | select(.name == "Tag both images") | .run' "$workflow")"

# tag_images NAME WANT_STATUS WANT_TAGGING FAIL -> run the step, with the
# docker commands that match FAIL failing, and check its status and the
# commands that tag.
tag_images() {
  local rc=0
  : >"$work/log"
  (
    trap - ERR
    export PATH="$work/bin:$PATH" FAKE_LOG="$work/log" FAKE_FAIL="$4"
    export SERVER=example/server@sha256:1 WEB=example/web@sha256:2 TAG_NAMES=$'1.2.3\n1.2\nlatest'
    bash -e -c "$step" >/dev/null 2>&1
  ) || rc=$?
  expect "$1" "$2 $3" "$rc $(sed -n 's/^buildx imagetools create //p' "$work/log" | paste -sd ';' -)"
}
server="--tag example/server:1.2.3 --tag example/server:1.2 --tag example/server:latest example/server@sha256:1"
web="--tag example/web:1.2.3 --tag example/web:1.2 --tag example/web:latest example/web@sha256:2"
tag_images "it gives both every tag" 0 "$server;$web" ""
tag_images "if the web image isn't there, it tags neither" 1 "" "inspect example/web"
tag_images "it tries three times, then fails" 1 "$server;$web;$web;$web" "create .*example/web"

[[ "$failures" -eq 0 ]] || die "$failures release test(s) failed. See the errors above."
log_ok "Release tests passed"
