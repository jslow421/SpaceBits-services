#!/usr/bin/env bash
set -euo pipefail

assembly=$(realpath "$1")
cd "$(dirname "$0")/.."
: "${STACK:?}" "${AWS_ACCOUNT_ID:?}" "${AWS_REGION:?}" \
  "${GITHUB_RUN_ID:?}" "${GITHUB_RUN_ATTEMPT:?}"
case "$STACK" in
  SpaceRustStack|SpaceCloudStack) ;;
  *) echo "Unknown stack." >&2; exit 1 ;;
esac

# Keep a deployment from creating a duplicate of an existing production stack.
live=$(aws cloudformation describe-stacks --stack-name "$STACK" --output json)
stack_id=$(jq -er '.Stacks[0].StackId' <<<"$live")
case "$stack_id" in
  "arn:aws:cloudformation:$AWS_REGION:$AWS_ACCOUNT_ID:stack/$STACK/"*) ;;
  *) echo "Existing stack is outside the configured production account and region." >&2; exit 1 ;;
esac

artifact=$(jq -ce --arg stack "$STACK" '
  .artifacts[$stack]
  | select(.type == "aws:cloudformation:stack"
    and (.properties.stackName // $stack) == $stack
    and .properties.templateFile == ($stack + ".template.json"))
' "$assembly/manifest.json") || {
  echo "Checked assembly is missing the selected stack artifact." >&2
  exit 1
}
target=$(jq -er '.environment' <<<"$artifact")

case "$STACK:$target" in
  *:"aws://$AWS_ACCOUNT_ID/$AWS_REGION"|SpaceRustStack:aws://unknown-account/unknown-region) ;;
  *) echo "Checked assembly targets a different account or region." >&2; exit 1 ;;
esac

# CDK can change termination protection or delete an empty stack even in
# prepare mode. Check both before invoking it.
live_protection=$(jq -er '.Stacks[0].EnableTerminationProtection | booleans | tostring' <<<"$live")
desired_protection=$(jq -er '(.properties.terminationProtection // false) | booleans | tostring' <<<"$artifact")
if [[ "$desired_protection" != "$live_protection" ]]; then
  echo "Termination protection differs from production. Align the stack before deployment." >&2
  exit 1
fi
if ! jq -e --arg stack "$STACK" '
  if $stack == "SpaceCloudStack" then
    .Resources.spacecloudbucket32630F7B
    | .Type == "AWS::S3::Bucket" and .Properties.BucketName == "spaceclouddatabucket"
  else
    .Resources.SpaceBitsApi1430E65B
    | .Type == "AWS::ApiGateway::RestApi" and .Properties.Name == "SpaceBits API"
  end
' "$assembly/$STACK.template.json" >/dev/null; then
  echo "Checked template is missing the existing shared bucket or API." >&2
  exit 1
fi

change_set="spacebits-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
args=(deploy "$STACK" --app "$assembly" --exclusively --require-approval never
  --method prepare-change-set --change-set-name "$change_set")
if [[ "$STACK" == SpaceRustStack ]]; then
  args+=(--parameters "SpaceRustStack:HorizonsContact=${HORIZONS_CONTACT:-}")
  # Omitting this keeps the deployed address, so a missing secret cannot remove the subscription.
  if [[ -n "${ALERT_EMAIL:-}" ]]; then
    args+=(--parameters "SpaceRustStack:AlertEmail=$ALERT_EMAIL")
  fi
fi
infra/node_modules/.bin/cdk "${args[@]}"

# CDK exits without creating a change set when the stack needs no changes.
change_set_id=$(aws cloudformation list-change-sets --stack-name "$stack_id" --output json |
  jq -r --arg name "$change_set" '.Summaries[] | select(.ChangeSetName == $name) | .ChangeSetId')
if [[ -z "$change_set_id" ]]; then
  echo "CDK made no change set for $STACK."
  exit 0
fi
changes=$(aws cloudformation describe-change-set --stack-name "$stack_id" \
  --change-set-name "$change_set_id" --output json)

if jq -e '
  .Status == "FAILED" and ((.Changes // []) == [])
  and ((.StatusReason // "") |
    startswith("The submitted information didn\u0027t contain changes.")
    or startswith("No updates are to be performed."))
' <<<"$changes" >/dev/null; then
  echo "CloudFormation reports no changes for $STACK."
  exit 0
fi

jq -r '.Changes[]?.ResourceChange | [.Action, .LogicalResourceId, .ResourceType, (.Replacement // "-")] | @tsv' <<<"$changes"
# Route changes rotate the REST API deployment while retaining the stage and
# public endpoint. Missed-collection alarms, matched by logical ID, can be
# removed. The other exceptions cover CDK metadata and ARN references to
# resources updated in place in this change set.
if ! jq -e --slurpfile template "$assembly/$STACK.template.json" '
  def metadata_refresh($resource):
    $resource.LogicalResourceId == "CDKMetadata"
    and $resource.ResourceType == "AWS::CDK::Metadata"
    and ($resource.Details | length == 1)
    and ($resource.Details[0] |
      .Target.Attribute == "Properties"
      and .Target.Name == "Analytics"
      and .Target.RequiresRecreation == "Conditionally"
      and .Evaluation == "Static"
      and .ChangeSource == "DirectModification"
      and .CausingEntity == null);

  def arn_reference_refresh($resource; $resources):
    ($template[0].Resources[$resource.LogicalResourceId]) as $definition
    | $definition.Type == $resource.ResourceType
    and all($resource.Details[];
      . as $detail
      | (($detail.CausingEntity // "") | split(".")) as $reference
      | (
          if $resource.ResourceType == "Custom::LogRetention"
            and $detail.Target.Name == "ServiceToken"
            and $detail.Target.RequiresRecreation == "Conditionally"
          then "AWS::Lambda::Function"
          elif $resource.ResourceType == "AWS::Lambda::Permission"
            and $detail.Target.RequiresRecreation == "Always"
          then (
            if $detail.Target.Name == "FunctionName" then "AWS::Lambda::Function"
            elif $detail.Target.Name == "SourceArn" then "AWS::Events::Rule"
            else null end
          )
          else null end
        ) as $dependency_type
      | $dependency_type != null
          and $detail.Target.Attribute == "Properties"
          and $detail.Evaluation == "Dynamic"
          and $detail.ChangeSource == "ResourceAttribute"
          and ($reference | length == 2)
          and $reference[1] == "Arn"
          and ($definition.Properties[$detail.Target.Name] == {"Fn::GetAtt": $reference})
          and $template[0].Resources[$reference[0]].Type == $dependency_type
          and any($resources[];
            .LogicalResourceId == $reference[0]
            and .ResourceType == $dependency_type
            and .Action == "Modify"
            and .Replacement == "False"));

  .Status == "CREATE_COMPLETE" and .ExecutionStatus == "AVAILABLE"
  and (.Changes | type == "array" and length > 0)
  and ([.Changes[].ResourceChange] as $resources
    | all($resources[]; . as $r |
      $r.ResourceType == "AWS::ApiGateway::Deployment"
      or ($r.Action == "Remove" and $r.ResourceType == "AWS::CloudWatch::Alarm"
        and (($r.LogicalResourceId // "") | contains("MissedCollections")))
      or $r.Action == "Add"
      or ($r.Action == "Modify" and $r.Replacement == "False")
      or ($r.Action == "Modify" and $r.Replacement == "Conditional"
        and $r.Scope == ["Properties"]
        and ($r.Details | type == "array" and length > 0)
        and (metadata_refresh($r)
          or (($r.ResourceType | IN("Custom::LogRetention", "AWS::Lambda::Permission"))
            and arn_reference_refresh($r; $resources))))))
' <<<"$changes" >/dev/null; then
  echo "Blocked or unavailable change set. Review $change_set_id before proceeding." >&2
  exit 1
fi

# Execute the inspected change set by ARN to avoid regenerating it.
aws cloudformation execute-change-set --stack-name "$stack_id" --change-set-name "$change_set_id"
aws cloudformation wait stack-update-complete --stack-name "$stack_id"
