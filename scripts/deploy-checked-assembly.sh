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
# public endpoint. Block other replacements or removals for separate review.
if ! jq -e '
  .Status == "CREATE_COMPLETE" and .ExecutionStatus == "AVAILABLE"
  and (.Changes | type == "array" and length > 0)
  and all(.Changes[]; .ResourceChange as $r |
    $r.ResourceType == "AWS::ApiGateway::Deployment"
    or $r.Action == "Add"
    or ($r.Action == "Modify" and $r.Replacement == "False"))
' <<<"$changes" >/dev/null; then
  echo "Blocked or unavailable change set. Review $change_set_id before proceeding." >&2
  exit 1
fi

# Execute the inspected change set by ARN to avoid regenerating it.
aws cloudformation execute-change-set --stack-name "$stack_id" --change-set-name "$change_set_id"
aws cloudformation wait stack-update-complete --stack-name "$stack_id"
