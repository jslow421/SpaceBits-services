#!/usr/bin/env bash
set -euo pipefail

sandbox=$(mktemp -d)
trap 'rm -rf "$sandbox"' EXIT
mkdir -p "$sandbox"/{bin,scripts,assembly,infra/node_modules/.bin}
cp "$(dirname "$0")/deploy-checked-assembly.sh" "$sandbox/scripts/"

export PATH="$sandbox/bin:$PATH"
export AWS_ACCOUNT_ID=123456789012 AWS_REGION=us-east-1
export GITHUB_RUN_ID=34 GITHUB_RUN_ATTEMPT=1
export CALLS="$sandbox/calls"

cat > "$sandbox/infra/node_modules/.bin/cdk" <<'CDK'
#!/usr/bin/env bash
printf '%s\n' "$@" >> "$CALLS"
CDK
cat > "$sandbox/bin/aws" <<'AWS'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$2" >> "$CALLS"
case "$2" in
  describe-stacks)
    printf '{"Stacks":[{"StackId":"arn:aws:cloudformation:%s:%s:stack/%s/test","EnableTerminationProtection":%s}]}\n' \
      "$AWS_REGION" "${RETURNED_ACCOUNT:-$AWS_ACCOUNT_ID}" "$STACK" "${LIVE_PROTECTION:-false}"
    ;;
  list-change-sets)
    if [[ "$SCENARIO" == noop ]]; then
      printf '%s\n' '{"Summaries":[]}'
    else
      printf '%s\n' '{"Summaries":[{"ChangeSetName":"spacebits-34-1","ChangeSetId":"change-set-arn"}]}'
    fi
    ;;
  describe-change-set)
    case "$SCENARIO" in
      no_updates)
        printf '%s\n' '{"Status":"FAILED","StatusReason":"No updates are to be performed."}'
        exit 0
        ;;
      no_changes)
        printf '%s\n' "{\"Status\":\"FAILED\",\"Changes\":[],\"StatusReason\":\"The submitted information didn't contain changes.\"}"
        exit 0
        ;;
      failed)
        printf '%s\n' '{"Status":"FAILED","Changes":[],"StatusReason":"Another operation is in progress."}'
        exit 0
        ;;
      replace) change='{"Action":"Modify","ResourceType":"AWS::S3::Bucket","Replacement":"Conditional"}' ;;
      remove) change='{"Action":"Remove","ResourceType":"AWS::IAM::Role"}' ;;
      rotate) change='{"Action":"Remove","ResourceType":"AWS::ApiGateway::Deployment"}' ;;
      *) change='{"Action":"Modify","ResourceType":"AWS::Lambda::Function","Replacement":"False"}' ;;
    esac
    printf '{"Status":"CREATE_COMPLETE","ExecutionStatus":"AVAILABLE","Changes":[{"ResourceChange":%s}]}\n' "$change"
    ;;
  execute-change-set)
    [[ "$*" == *"--change-set-name change-set-arn" ]]
    ;;
  wait)
    [[ "$3" == stack-update-complete ]]
    ;;
  *) exit 1 ;;
esac
AWS
chmod +x "$sandbox/bin/aws" "$sandbox/infra/node_modules/.bin/cdk"

write_manifest() {
  jq -n --arg stack "$STACK" --arg env "$1" --arg physical "${2:-}" '
    {artifacts: {($stack): {type: "aws:cloudformation:stack", environment: $env,
      properties: {templateFile: ($stack + ".template.json")}}}}
    | if $physical == "" then . else .artifacts[$stack].properties.stackName = $physical end
  ' > "$sandbox/assembly/manifest.json"
}

if [[ $# == 2 ]]; then
  export AWS_ACCOUNT_ID=939984321277
  cp "$1/manifest.json" "$sandbox/rust.manifest"
  cp "$1/SpaceRustStack.template.json" "$sandbox/assembly/"
  cp "$2/manifest.json" "$sandbox/go.manifest"
  cp "$2/SpaceCloudStack.template.json" "$sandbox/assembly/"
else
  printf '%s\n' '{"Resources":{"SpaceBitsApi1430E65B":{"Type":"AWS::ApiGateway::RestApi","Properties":{"Name":"SpaceBits API"}}}}' \
    > "$sandbox/assembly/SpaceRustStack.template.json"
  printf '%s\n' '{"Resources":{"spacecloudbucket32630F7B":{"Type":"AWS::S3::Bucket","Properties":{"BucketName":"spaceclouddatabucket"}}}}' \
    > "$sandbox/assembly/SpaceCloudStack.template.json"
fi

check() {
  local result=$1 execution=$2 status=0
  : > "$CALLS"
  bash "$sandbox/scripts/deploy-checked-assembly.sh" "$sandbox/assembly" > "$sandbox/output" 2>&1 || status=$?
  if [[ "$status" != "$result" ]] || [[ $(grep -c '^execute-change-set$' "$CALLS") != "$execution" ]]; then
    cat "$sandbox/output" "$CALLS"
    exit 1
  fi
}

export STACK=SpaceRustStack HORIZONS_CONTACT=spacebits@example.com SCENARIO=rotate
write_manifest aws://unknown-account/unknown-region
if [[ -f "$sandbox/rust.manifest" ]]; then cp "$sandbox/rust.manifest" "$sandbox/assembly/manifest.json"; fi
check 0 1
grep -Fxq 'SpaceRustStack:HorizonsContact=spacebits@example.com' "$CALLS"

export HORIZONS_CONTACT='' SCENARIO=noop
check 0 0
grep -Fxq 'SpaceRustStack:HorizonsContact=' "$CALLS"

export STACK=SpaceCloudStack SCENARIO=update
write_manifest "aws://$AWS_ACCOUNT_ID/$AWS_REGION"
if [[ -f "$sandbox/go.manifest" ]]; then cp "$sandbox/go.manifest" "$sandbox/assembly/manifest.json"; fi
check 0 1
if grep -q 'HorizonsContact' "$CALLS"; then exit 1; fi

for SCENARIO in no_changes no_updates; do
  check 0 0
done
for SCENARIO in replace remove failed; do
  check 1 0
done

write_manifest "aws://$AWS_ACCOUNT_ID/$AWS_REGION" OtherStack
check 1 0
write_manifest "aws://999999999999/$AWS_REGION"
check 1 0
write_manifest "aws://$AWS_ACCOUNT_ID/$AWS_REGION"
export RETURNED_ACCOUNT=999999999999
check 1 0
export RETURNED_ACCOUNT=$AWS_ACCOUNT_ID LIVE_PROTECTION=true
check 1 0
export LIVE_PROTECTION=false
printf '%s\n' '{"Resources":{}}' > "$sandbox/assembly/SpaceCloudStack.template.json"
check 1 0

printf '%s\n' 'Deployment safeguards passed (offline mocks).'
