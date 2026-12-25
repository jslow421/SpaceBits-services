package main

import (
	"testing"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/assertions"
	"github.com/aws/jsii-runtime-go"
)

func TestSpaceCloudStack(t *testing.T) {
	template := assertions.Template_FromStack(SpaceCloudInfraStack(awscdk.NewApp(nil), "SpaceCloudStack", nil), nil)

	t.Run("protect shared bucket", func(t *testing.T) {
		template.HasResource(jsii.String("AWS::S3::Bucket"), map[string]any{
			"DeletionPolicy":      "Retain",
			"UpdateReplacePolicy": "Retain",
			"Properties":          map[string]any{"BucketName": "spaceclouddatabucket"},
		})
	})

	t.Run("preserve launch collector contract and schedule", func(t *testing.T) {
		template.HasResourceProperties(jsii.String("AWS::Lambda::Function"), map[string]any{
			"Architectures": []string{"arm64"},
			"FunctionName":  "SpaceCloudStack-GetLaunches",
			"Runtime":       "provided.al2023",
			"Environment": map[string]any{"Variables": map[string]any{
				"DATA_BUCKET": map[string]any{"Ref": "spacecloudbucket32630F7B"},
				"BUCKET_KEY":  "launches.json",
			}},
		})
		template.HasResourceProperties(jsii.String("AWS::Events::Rule"), map[string]any{
			"Name":               "dataBuilderEventTwiceDaily",
			"ScheduleExpression": "cron(0/15 * * * ? *)",
			"State":              "ENABLED",
			"Targets": []any{map[string]any{
				"Arn": map[string]any{"Fn::GetAtt": []string{"GetLaunches1F00855E", "Arn"}},
				"Id":  "Target0",
			}},
		})
	})

	t.Run("grant the launch collector only logging and writes to launches.json", func(t *testing.T) {
		template.HasResourceProperties(jsii.String("AWS::IAM::Role"), map[string]any{
			"ManagedPolicyArns": []any{map[string]any{
				"Fn::Join": []any{"", []any{
					"arn:", map[string]any{"Ref": "AWS::Partition"}, ":iam::aws:policy/service-role/AWSLambdaBasicExecutionRole",
				}},
			}},
		})
		template.HasResourceProperties(jsii.String("AWS::IAM::Policy"), map[string]any{
			"PolicyDocument": map[string]any{"Statement": []any{map[string]any{
				"Action": "s3:PutObject",
				"Effect": "Allow",
				"Resource": map[string]any{"Fn::Join": []any{"", []any{
					map[string]any{"Fn::GetAtt": []string{"spacecloudbucket32630F7B", "Arn"}}, "/launches.json",
				}}},
			}}},
			"Roles": []any{map[string]any{"Ref": "S3LambdaRoleB1E5D5C9"}},
		})
	})
}
