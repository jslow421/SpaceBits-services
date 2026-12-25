import * as cdk from "aws-cdk-lib";
import { Construct } from "constructs";
import * as functions from "./functions/functions";
import * as api from "./api/api";
import { addDeepSpaceFeed } from "./deep-space";
import { addSnapshotFeeds } from "./snapshot-feeds";

export class SpaceRustStack extends cdk.Stack {
	constructor(scope: Construct, id: string, props?: cdk.StackProps) {
		super(scope, id, props);

		const bucket = cdk.aws_s3.Bucket.fromBucketName(this, "SpaceCloudBucket", "spaceclouddatabucket");

		const readFunction = functions.readFunction(this, bucket);
		const nearEarthObjectsRetrievalFunction = functions.nearEarthObjectsRetrievalFunction(this, bucket);
		const retrieveNearEarthObjectsFunction = functions.retrieveNearEarthObjectsFunction(this, bucket);
		const getAndStorePeopleInSpaceFunction = functions.getAndStorePeopleInSpaceFunction(this, bucket);
		const getUpcomingLaunchJsonForApi = functions.getUpcomingLaunchJsonForApi(this, bucket);

		// Move the other functions to their own roles before narrowing the shared role.
		const legacyRole = nearEarthObjectsRetrievalFunction.role!.node.defaultChild as cdk.aws_iam.CfnRole;
		for (const fn of [
			readFunction,
			retrieveNearEarthObjectsFunction,
			getAndStorePeopleInSpaceFunction,
			getUpcomingLaunchJsonForApi,
		]) {
			legacyRole.addResourceDependency(fn.node.defaultChild as cdk.aws_lambda.CfnFunction);
		}

		// Api Gateway
		const spaceBitsApi = api.createRestApi(this);

		// Read people endpoint
		const readPeopleResource = spaceBitsApi.root.addResource("people");
		readPeopleResource.addMethod("GET", new cdk.aws_apigateway.LambdaIntegration(readFunction), {
			apiKeyRequired: false,
		});

		// Retrieve Near Earth Objects endpoint
		const retrieveNearEarthObjectsResource = spaceBitsApi.root.addResource("neo");
		retrieveNearEarthObjectsResource.addMethod(
			"GET",
			new cdk.aws_apigateway.LambdaIntegration(retrieveNearEarthObjectsFunction),
			{
				apiKeyRequired: true,
			},
		);

		// Get upcoming launches endpoint
		const retrieveUpcomingLaunchesResource = spaceBitsApi.root.addResource("upcomingLaunches");
		retrieveUpcomingLaunchesResource.addMethod(
			"GET",
			new cdk.aws_apigateway.LambdaIntegration(getUpcomingLaunchJsonForApi),
			{
				apiKeyRequired: false,
			},
		);

		// API usage plan
		const spaceBitsApiUsagePlan = api.createApiUsagePlan(this, spaceBitsApi);

		// Event rules
		const everyTwoHoursEventRule = new cdk.aws_events.Rule(this, "everyTwoHoursEventRule", {
			schedule: cdk.aws_events.Schedule.rate(cdk.Duration.hours(2)),
			enabled: true,
			ruleName: "everyTwoHoursEventRule",
		});

		// Event to run twice daily
		//    const twiceDailyEventRule = new cdk.aws_events.Rule(
		//      this,
		//      "twiceDailyEventRule",
		//      {
		//        schedule: cdk.aws_events.Schedule.cron({
		//          hour: "0/12",
		//          minute: "0",
		//        }),
		//      }
		//    );

		// Event to run daily
		const dailyEventRule = new cdk.aws_events.Rule(this, "dailyEventRule", {
			schedule: cdk.aws_events.Schedule.cron({
				minute: "0",
				hour: "5",
			}),
			enabled: true,
		});

		// Add targets to event rules
		everyTwoHoursEventRule.addTarget(new cdk.aws_events_targets.LambdaFunction(getAndStorePeopleInSpaceFunction));
		dailyEventRule.addTarget(new cdk.aws_events_targets.LambdaFunction(nearEarthObjectsRetrievalFunction));

		// Key for API usage plan
		const apiKey = spaceBitsApi.addApiKey("SpaceBitsApiKey");
		spaceBitsApiUsagePlan.addApiKey(apiKey);

		addDeepSpaceFeed(this, bucket, spaceBitsApi);
		addSnapshotFeeds(this, bucket, spaceBitsApi);
	}
}
