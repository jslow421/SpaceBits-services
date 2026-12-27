import * as cdk from "aws-cdk-lib";
import * as lambda from "aws-cdk-lib/aws-lambda";
import { IBucket } from "aws-cdk-lib/aws-s3";
import { createLambdaRole } from "../iam/iam";

interface GoLambdaProps {
	id: string;
	functionName: string;
	asset: string;
	snapshotKey: string;
	snapshotAction: "s3:GetObject" | "s3:PutObject";
	description?: string;
	parameterName?: string;
	roleId?: string;
}

export function getUpcomingLaunchJsonForApi(stack: cdk.Stack, bucket: IBucket): lambda.Function {
	return createGoLambda(stack, bucket, {
		id: "getUpcomingLaunchJsonForApi",
		functionName: `${stack.stackName}-get-upcoming-launch-json-for-api`,
		asset: "readupcominglaunches",
		snapshotKey: "launches.json",
		snapshotAction: "s3:GetObject",
	});
}

export function readFunction(stack: cdk.Stack, bucket: IBucket): lambda.Function {
	return createGoLambda(stack, bucket, {
		id: "ReadPeopleInSpaceRustFunction",
		functionName: "read-people-in-space-rust",
		asset: "readpeople",
		snapshotKey: "people_in_space.json",
		snapshotAction: "s3:GetObject",
	});
}

export function getAndStorePeopleInSpaceFunction(stack: cdk.Stack, bucket: IBucket): lambda.Function {
	return createGoLambda(stack, bucket, {
		id: "GetAndStorePeopleInSpaceFunction",
		functionName: "get-and-store-people-in-space",
		asset: "getpeopleinspacedata",
		snapshotKey: "people_in_space.json",
		snapshotAction: "s3:PutObject",
		description: "This function gets the people in space data and stores it in the bucket.",
	});
}

export function retrieveNearEarthObjectsFunction(stack: cdk.Stack, bucket: IBucket): lambda.Function {
	return createGoLambda(stack, bucket, {
		id: "RetrieveNearEarthObjectsFunction",
		functionName: `${stack.stackName}-RetrieveStoredNEOJsonForApi`,
		asset: "retrievenearearthobjects",
		snapshotKey: "near_earth_objects.json",
		snapshotAction: "s3:GetObject",
	});
}

export function nearEarthObjectsRetrievalFunction(stack: cdk.Stack, bucket: IBucket): lambda.Function {
	return createGoLambda(stack, bucket, {
		id: "NearEarthObjectsRustFunction",
		functionName: `${stack.stackName}-retrieve-near-earth-objects-rust`,
		asset: "readnearearthobjects",
		snapshotKey: "near_earth_objects.json",
		snapshotAction: "s3:PutObject",
		parameterName: "/space_cloud/keys/nasa_api_key",
		// Keep the existing role and default policy logical IDs for an in-place update.
		roleId: "SpaceBitsLambdaRole",
	});
}

function createGoLambda(stack: cdk.Stack, bucket: IBucket, props: GoLambdaProps): lambda.Function {
	const role = createLambdaRole(stack, props.roleId ?? `${props.id}Role`, props.functionName);
	role.addToPolicy(new cdk.aws_iam.PolicyStatement({
		actions: [props.snapshotAction],
		resources: [bucket.arnForObjects(props.snapshotKey)],
	}));

	const environment: Record<string, string> = {
		BUCKET_NAME: bucket.bucketName,
		FILE_NAME: props.snapshotKey,
	};
	if (props.parameterName) {
		environment.KEY_LOCATION = props.parameterName;
		role.addToPolicy(new cdk.aws_iam.PolicyStatement({
			actions: ["ssm:GetParameter"],
			resources: [stack.formatArn({
				service: "ssm",
				resource: "parameter",
				resourceName: props.parameterName.slice(1),
				arnFormat: cdk.ArnFormat.SLASH_RESOURCE_NAME,
			})],
		}));
	}

	return new lambda.Function(stack, props.id, {
		functionName: props.functionName,
		runtime: lambda.Runtime.PROVIDED_AL2023,
		memorySize: 128,
		timeout: cdk.Duration.seconds(30),
		code: lambda.Code.fromAsset(`../functions/out/${props.asset}`),
		handler: "bootstrap",
		architecture: lambda.Architecture.ARM_64,
		role,
		logRetention: cdk.aws_logs.RetentionDays.ONE_WEEK,
		environment,
		description: props.description,
	});
}
