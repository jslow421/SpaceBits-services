#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

check_ci_run() {
  : "${GITHUB_REPOSITORY:?}" "${GITHUB_SHA:?}"
  local attempt head run

  [[ "${GITHUB_REF:-}" == refs/heads/main ]] || fail "Releases require the main branch."
  [[ "${CI_RUN_ID:-}" =~ ^[1-9][0-9]*$ ]] || fail "Expected a numeric Backend CI run ID."

  run=$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$CI_RUN_ID")
  attempt=$(jq -er --arg id "$CI_RUN_ID" --arg sha "$GITHUB_SHA" --arg repo "$GITHUB_REPOSITORY" '
    select((.id | tostring) == $id and .path == ".github/workflows/backend-ci.yml"
      and .event == "push" and .head_branch == "main"
      and .repository.full_name == $repo and .head_repository.full_name == $repo
      and .head_sha == $sha and .status == "completed" and .conclusion == "success")
    | .run_attempt | tostring | select(test("^[1-9][0-9]*$"))
  ' <<<"$run") || fail "Use a successful Backend CI push run for main at $GITHUB_SHA."
  if [[ -n "${CI_RUN_ATTEMPT:-}" && "$attempt" != "$CI_RUN_ATTEMPT" ]]; then
    fail "The Backend CI attempt changed. Use the latest successful run."
  fi
  head=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" --jq .object.sha)
  [[ "$head" == "$GITHUB_SHA" ]] || fail "Main advanced. Release the build for the current commit."
  printf '%s\n' "$attempt"
}

select_release() {
  local stacks attempt
  case "${GITHUB_EVENT_NAME:-}" in
    workflow_run)
      [[ "${CI_RUN_ATTEMPT:-}" =~ ^[1-9][0-9]*$ ]] || fail "Expected a numeric Backend CI run attempt."
      stacks="SpaceCloudStack SpaceRustStack"
      ;;
    workflow_dispatch)
      case "${SELECTED_STACK:-}" in
        SpaceCloudStack|SpaceRustStack) stacks="$SELECTED_STACK" ;;
        *) fail "Choose an existing stack to deploy." ;;
      esac
      ;;
    *) fail "Unsupported release event." ;;
  esac

  attempt=$(check_ci_run)
  printf 'run_id=%s\nrun_attempt=%s\nstacks=%s\n' "$CI_RUN_ID" "$attempt" "$stacks" >> "${GITHUB_OUTPUT:?}"
}

check_release() {
  [[ "${CI_RUN_ATTEMPT:-}" =~ ^[1-9][0-9]*$ ]] || fail "Expected the verified Backend CI run attempt."
  check_ci_run > /dev/null
}

select_stacks() {
  : "${RUNNER_TEMP:?}"
  case "${RELEASE_STACKS:-}" in
    "SpaceCloudStack SpaceRustStack") stacks=(SpaceCloudStack SpaceRustStack) ;;
    SpaceCloudStack|SpaceRustStack) stacks=("$RELEASE_STACKS") ;;
    *) fail "Expected a verified release stack selection." ;;
  esac
}

unpack_assemblies() {
  local stack dir
  for stack in "${stacks[@]}"; do
    dir="$RUNNER_TEMP/checked-assembly/$stack"
    mkdir -p "$dir"
    tar -xzf "$RUNNER_TEMP/backend-assemblies/$stack.tar.gz" -C "$dir"
    [[ -s "$dir/manifest.json" && -s "$dir/$stack.template.json" ]] ||
      fail "Missing checked assembly for $stack."
  done
}

deploy_stacks() {
  local stack
  for stack in "${stacks[@]}"; do
    check_release
    (
      unset GH_TOKEN GITHUB_TOKEN
      export STACK="$stack"
      exec bash "$(dirname "$0")/deploy-checked-assembly.sh" "$RUNNER_TEMP/checked-assembly/$stack"
    )
  done
}

case "${1:-}" in
  verify) select_release ;;
  check) check_release ;;
  unpack) select_stacks; unpack_assemblies ;;
  deploy) select_stacks; deploy_stacks ;;
  *) fail "Expected verify, check, unpack or deploy." ;;
esac
