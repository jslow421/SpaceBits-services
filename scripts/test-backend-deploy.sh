#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
sandbox=$(mktemp -d)
trap 'rm -rf "$sandbox"' EXIT
mkdir -p "$sandbox"/{bin,scripts,assembly,backend-assemblies}
cp "$root/scripts/backend-release.sh" "$sandbox/scripts/"

export PATH="$sandbox/bin:$PATH"
export RUNNER_TEMP="$sandbox" GITHUB_OUTPUT="$sandbox/outputs"
export GITHUB_REPOSITORY=example/spacebits GITHUB_REF=refs/heads/main GITHUB_SHA=main-sha
export GITHUB_EVENT_NAME=workflow_run CI_RUN_ID=37 CI_RUN_ATTEMPT=2
export GH_TOKEN=mock GITHUB_TOKEN=mock

cat > "$sandbox/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -eu
[[ "$1" == api && "$GH_TOKEN" == mock ]]
case "$2" in
  "repos/$GITHUB_REPOSITORY/actions/runs/37") cat "$RUNNER_TEMP/run.json" ;;
  "repos/$GITHUB_REPOSITORY/git/ref/heads/main")
    [[ "$3" == --jq && "$4" == .object.sha ]]
    cat "$RUNNER_TEMP/main"
    ;;
  *) exit 1 ;;
esac
MOCK

cat > "$sandbox/scripts/deploy-checked-assembly.sh" <<'MOCK'
#!/usr/bin/env bash
set -eu
[[ "$1" == "$RUNNER_TEMP/checked-assembly/$STACK" ]]
[[ -s "$1/$STACK.template.json" ]]
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
echo "$STACK" >> "$RUNNER_TEMP/deployments"
if [[ "$STACK" == SpaceCloudStack && "${ADVANCE_MAIN:-}" == yes ]]; then
  echo next-sha > "$RUNNER_TEMP/main"
fi
[[ "$STACK" != "${FAIL_STACK:-}" ]]
MOCK
chmod +x "$sandbox/bin/gh"

run() {
  bash "$sandbox/scripts/backend-release.sh" "$@"
}

use_verified_selection() {
  CI_RUN_ID=$(sed -n 's/^run_id=//p' "$GITHUB_OUTPUT")
  CI_RUN_ATTEMPT=$(sed -n 's/^run_attempt=//p' "$GITHUB_OUTPUT")
  RELEASE_STACKS=$(sed -n 's/^stacks=//p' "$GITHUB_OUTPUT")
  export CI_RUN_ID CI_RUN_ATTEMPT RELEASE_STACKS
}

reject() {
  if run "$1" > "$sandbox/log" 2>&1; then
    printf 'Unexpected success for %s (%s)\n' "$1" "$2" >&2
    exit 1
  fi
}

cat > "$sandbox/good.json" <<'JSON'
{"id":37,"path":".github/workflows/backend-ci.yml","event":"push","head_branch":"main",
 "repository":{"full_name":"example/spacebits"},"head_repository":{"full_name":"example/spacebits"},
 "head_sha":"main-sha","status":"completed","conclusion":"success","run_attempt":2}
JSON
cp "$sandbox/good.json" "$sandbox/run.json"
printf '%s\n' "$GITHUB_SHA" > "$sandbox/main"

run verify
diff "$GITHUB_OUTPUT" - <<'OUTPUT'
run_id=37
run_attempt=2
stacks=SpaceCloudStack SpaceRustStack
OUTPUT
: > "$GITHUB_OUTPUT"

for mutation in \
  '.id = 36' \
  '.path = ".github/workflows/other.yml"' \
  '.event = "pull_request"' \
  '.head_branch = "feature"' \
  '.repository.full_name = "another/spacebits"' \
  '.head_repository.full_name = "fork/spacebits"' \
  '.head_sha = "old-sha"' \
  '.status = "in_progress"' \
  '.conclusion = "failure"' \
  '.run_attempt = 3'; do
  jq "$mutation" "$sandbox/good.json" > "$sandbox/run.json"
  reject verify "$mutation"
done
cp "$sandbox/good.json" "$sandbox/run.json"
CI_RUN_ID='37?bad' reject verify "invalid run ID"
CI_RUN_ATTEMPT='' reject verify "missing event attempt"
GITHUB_REF=refs/tags/main reject verify "tag ref"
echo next-sha > "$sandbox/main"
reject verify "superseded commit"
echo "$GITHUB_SHA" > "$sandbox/main"
test ! -s "$GITHUB_OUTPUT"

export GITHUB_EVENT_NAME=workflow_dispatch CI_RUN_ATTEMPT='' SELECTED_STACK=SpaceRustStack
run verify
diff "$GITHUB_OUTPUT" - <<'OUTPUT'
run_id=37
run_attempt=2
stacks=SpaceRustStack
OUTPUT
SELECTED_STACK='' reject verify "missing manual stack"
SELECTED_STACK=third-stack reject verify "invalid manual stack"

for stack in SpaceCloudStack SpaceRustStack; do
  echo '{}' > "$sandbox/assembly/manifest.json"
  echo '{}' > "$sandbox/assembly/$stack.template.json"
  tar -czf "$sandbox/backend-assemblies/$stack.tar.gz" -C "$sandbox/assembly" manifest.json "$stack.template.json"
done

export GITHUB_EVENT_NAME=workflow_run CI_RUN_ATTEMPT=2
: > "$GITHUB_OUTPUT"
run verify
use_verified_selection

mv "$sandbox/backend-assemblies/SpaceRustStack.tar.gz" "$sandbox/second.tar.gz"
reject unpack "missing second assembly"
mv "$sandbox/second.tar.gz" "$sandbox/backend-assemblies/SpaceRustStack.tar.gz"
run unpack

run deploy
printf '%s\n' SpaceCloudStack SpaceRustStack | diff "$sandbox/deployments" -
: > "$sandbox/deployments"
FAIL_STACK=SpaceCloudStack reject deploy "first deployment failed"
printf '%s\n' SpaceCloudStack | diff "$sandbox/deployments" -
: > "$sandbox/deployments"
ADVANCE_MAIN=yes reject deploy "main advanced after the first deployment"
printf '%s\n' SpaceCloudStack | diff "$sandbox/deployments" -
echo "$GITHUB_SHA" > "$sandbox/main"
: > "$sandbox/deployments"

export GITHUB_EVENT_NAME=workflow_dispatch CI_RUN_ATTEMPT=''
for stack in SpaceCloudStack SpaceRustStack; do
  : > "$GITHUB_OUTPUT"
  SELECTED_STACK="$stack" run verify
  use_verified_selection
  run deploy
done
printf '%s\n' SpaceCloudStack SpaceRustStack | diff "$sandbox/deployments" -

# The protected production job waits for verification before joining the release queue.
awk '
  /^concurrency:/ { exit 1 }
  /^  [a-z]+:$/ { job = $1 }
  /^    needs: verify$/ && job == "deploy:" { verified = 1 }
  /^    environment:/ {
    if (job != "deploy:" || $2 != "production") exit 1
    production = 1
  }
  /^      id-token: write$/ {
    if (job != "deploy:") exit 1
    oidc = 1
  }
  /^    concurrency:$/ {
    if (job != "deploy:") exit 1
    queued = 1
  }
  /^      group: backend-production$/ && job == "deploy:" { group = 1 }
  /^      cancel-in-progress: false$/ && job == "deploy:" { keepRunning = 1 }
  /^      queue: max$/ && job == "deploy:" { keepQueued = 1 }
  END {
    if (!(verified && production && oidc && queued && group && keepRunning && keepQueued)) exit 1
  }
' "$root/.github/workflows/backend-deploy.yml"

echo "Backend release workflow checks passed (offline mocks)."
