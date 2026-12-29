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
      fixture)
        cat "$CHANGE_FIXTURE"
        exit 0
        ;;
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
      remove_alarm) change='{"Action":"Remove","ResourceType":"AWS::CloudWatch::Alarm","LogicalResourceId":"PeopleMissedCollectionsE48E9C15"}' ;;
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

if [[ $# -ge 2 ]]; then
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
    echo "$STACK/$SCENARIO expected exit $result and $execution executions, got exit $status." >&2
    cat "$sandbox/output" "$CALLS"
    exit 1
  fi
}

export STACK=SpaceRustStack HORIZONS_CONTACT=spacebits@example.com SCENARIO=rotate
export ALERT_EMAIL=notify@example.com
write_manifest aws://unknown-account/unknown-region
if [[ -f "$sandbox/rust.manifest" ]]; then cp "$sandbox/rust.manifest" "$sandbox/assembly/manifest.json"; fi
check 0 1
grep -Fxq 'SpaceRustStack:HorizonsContact=spacebits@example.com' "$CALLS"
grep -Fxq 'SpaceRustStack:AlertEmail=notify@example.com' "$CALLS"
if grep -Fq "$ALERT_EMAIL" "$sandbox/output"; then
  echo "The deployment script printed the alert address." >&2
  exit 1
fi

export HORIZONS_CONTACT='' ALERT_EMAIL='' SCENARIO=noop
check 0 0
grep -Fxq 'SpaceRustStack:HorizonsContact=' "$CALLS"
if grep -q 'AlertEmail' "$CALLS"; then exit 1; fi
unset ALERT_EMAIL
check 0 0
if grep -q 'AlertEmail' "$CALLS"; then exit 1; fi

export STACK=SpaceCloudStack ALERT_EMAIL=notify@example.com SCENARIO=update
write_manifest "aws://$AWS_ACCOUNT_ID/$AWS_REGION"
if [[ -f "$sandbox/go.manifest" ]]; then cp "$sandbox/go.manifest" "$sandbox/assembly/manifest.json"; fi
check 0 1
if grep -Eq 'HorizonsContact|AlertEmail' "$CALLS"; then exit 1; fi

if [[ $# == 4 ]]; then
  export SCENARIO=fixture CHANGE_FIXTURE="$4"
  check 0 1
  export STACK=SpaceRustStack CHANGE_FIXTURE="$3"
  cp "$sandbox/rust.manifest" "$sandbox/assembly/manifest.json"
  check 0 1
  export STACK=SpaceCloudStack
  cp "$sandbox/go.manifest" "$sandbox/assembly/manifest.json"
fi

for SCENARIO in no_changes no_updates; do
  check 0 0
done
for SCENARIO in replace remove failed; do
  check 1 0
done

# Missed-collection alarms can be removed. No other alarm can, and their removal
# must not let any other change through.
export SCENARIO=remove_alarm
check 0 1
alarm='{"Action":"Remove","ResourceType":"AWS::CloudWatch::Alarm","LogicalResourceId":"PeopleMissedCollectionsE48E9C15"}'
export SCENARIO=fixture CHANGE_FIXTURE="$sandbox/alarm-removal.json"
for other in \
  '{"Action":"Remove","ResourceType":"AWS::CloudWatch::Alarm","LogicalResourceId":"PeopleCollectionErrors14DC4DBE"}' \
  '{"Action":"Remove","ResourceType":"AWS::CloudWatch::Alarm","LogicalResourceId":"ApiServerErrorsDFE5B564"}' \
  '{"Action":"Remove","ResourceType":"AWS::CloudWatch::Alarm"}' \
  '{"Action":"Remove","ResourceType":"AWS::IAM::Role","LogicalResourceId":"MissedCollectionsRole"}' \
  '{"Action":"Remove","ResourceType":"AWS::CloudWatch::CompositeAlarm","LogicalResourceId":"MissedCollectionsComposite"}' \
  '{"Action":"Modify","ResourceType":"AWS::S3::Bucket","Replacement":"Conditional"}' \
  '{"Action":"Modify","ResourceType":"AWS::CloudWatch::Alarm","LogicalResourceId":"PeopleMissedCollectionsE48E9C15","Replacement":"True"}'; do
  # Each change blocks on its own and alongside an allowed alarm removal.
  for allowed in '' "$alarm"; do
    jq -n --argjson other "$other" --argjson allowed "${allowed:-null}" '
      {Status: "CREATE_COMPLETE", ExecutionStatus: "AVAILABLE",
        Changes: [$allowed, $other | values | {ResourceChange: .}]}
    ' > "$CHANGE_FIXTURE"
    check 1 0
  done
done

# Reproduce the dependency-only changes from the release previews without
# requiring AWS access or recording live resource IDs.
template="$sandbox/assembly/SpaceCloudStack.template.json"
jq '
  .Resources += {
    MockFunction: {Type: "AWS::Lambda::Function"},
    MockRule: {Type: "AWS::Events::Rule"},
    MockRetention: {Type: "Custom::LogRetention", Properties: {ServiceToken: {"Fn::GetAtt": ["MockFunction", "Arn"]}}},
    MockPermission: {Type: "AWS::Lambda::Permission", Properties: {
      FunctionName: {"Fn::GetAtt": ["MockFunction", "Arn"]},
      SourceArn: {"Fn::GetAtt": ["MockRule", "Arn"]}}}
  }
' "$template" > "$sandbox/extended-template.json"
mv "$sandbox/extended-template.json" "$template"

jq -n '
  def change($id; $type; $replacement; $details):
    {ResourceChange: {Action: "Modify", LogicalResourceId: $id, ResourceType: $type,
      Replacement: $replacement, Scope: ["Properties"], Details: $details}};
  def arn($name; $replacement; $cause):
    {Target: {Attribute: "Properties", Name: $name, RequiresRecreation: $replacement},
      Evaluation: "Dynamic", ChangeSource: "ResourceAttribute", CausingEntity: $cause};
  {Status: "CREATE_COMPLETE", ExecutionStatus: "AVAILABLE", Changes: [
    change("CDKMetadata"; "AWS::CDK::Metadata"; "Conditional"; [
      {Target: {Attribute: "Properties", Name: "Analytics", RequiresRecreation: "Conditionally"},
        Evaluation: "Static", ChangeSource: "DirectModification"}]),
    change("MockRetention"; "Custom::LogRetention"; "Conditional"; [
      arn("ServiceToken"; "Conditionally"; "MockFunction.Arn")]),
    change("MockPermission"; "AWS::Lambda::Permission"; "Conditional"; [
      arn("SourceArn"; "Always"; "MockRule.Arn"), arn("FunctionName"; "Always"; "MockFunction.Arn")]),
    change("MockFunction"; "AWS::Lambda::Function"; "False"; []),
    change("MockRule"; "AWS::Events::Rule"; "False"; [])
  ]}
' > "$sandbox/refresh.json"
export SCENARIO=fixture CHANGE_FIXTURE="$sandbox/refresh.json"
check 0 1

export CHANGE_FIXTURE="$sandbox/blocked.json"
for mutation in \
  '.Changes[0].ResourceChange.LogicalResourceId = "OtherMetadata"' \
  '.Changes[0].ResourceChange.Details[0].Target.Name = "OtherProperty"' \
  '.Changes[0].ResourceChange.Details[0].Evaluation = "Dynamic"' \
  '.Changes[1].ResourceChange.Details[0].Target.RequiresRecreation = "Always"' \
  '.Changes[1].ResourceChange.Scope += ["Metadata"]' \
  '.Changes[1].ResourceChange.Details[0].ChangeSource = "DirectModification"' \
  '.Changes[2].ResourceChange.Details = []' \
  'del(.Changes[2].ResourceChange.Details)' \
  '.Changes[2].ResourceChange.Details[0].CausingEntity = "MockRule.Name"' \
  '.Changes[2].ResourceChange.Details[0].CausingEntity = "OtherRule.Arn" | .Changes[4].ResourceChange.LogicalResourceId = "OtherRule"' \
  '.Changes[2].ResourceChange.Details[0].Target.Name = "Principal"' \
  '.Changes[2].ResourceChange.Details += [(.Changes[2].ResourceChange.Details[0] | .Target.Name = "SourceAccount")]' \
  '.Changes[3].ResourceChange.Action = "Add"' \
  '.Changes[3].ResourceChange.ResourceType = "AWS::Events::Rule"' \
  '.Changes[3].ResourceChange.Replacement = "True"' \
  'del(.Changes[4])'; do
  jq "$mutation" "$sandbox/refresh.json" > "$CHANGE_FIXTURE"
  check 1 0
done
export CHANGE_FIXTURE="$sandbox/refresh.json"
jq 'del(.Resources.MockRule)' "$template" > "$sandbox/missing-rule-template.json"
mv "$sandbox/missing-rule-template.json" "$template"
check 1 0
export SCENARIO=update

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
