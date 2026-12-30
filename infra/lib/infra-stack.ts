import * as cdk from "aws-cdk-lib";
import { Construct } from "constructs";
import * as functions from "./functions/functions";
import * as api from "./api/api";
import { addAlarmNotifications } from "./alarm-notifications";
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
		const peopleCollectionInterval = cdk.Duration.hours(2);
		const everyTwoHoursEventRule = new cdk.aws_events.Rule(this, "everyTwoHoursEventRule", {
			schedule: cdk.aws_events.Schedule.rate(peopleCollectionInterval),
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

		new cdk.aws_cloudwatch.Alarm(this, "PeopleCollectionErrors", {
			alarmDescription: "The /people collector failed. Check its logs.",
			metric: getAndStorePeopleInSpaceFunction.metricErrors({ period: peopleCollectionInterval, statistic: "Sum" }),
			threshold: 1,
			evaluationPeriods: 1,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.NOT_BREACHING,
		});
		new cdk.aws_cloudwatch.Alarm(this, "PeopleMissedCollections", {
			alarmDescription: "The /people collector did not run for two collection periods.",
			metric: getAndStorePeopleInSpaceFunction.metricInvocations({ period: peopleCollectionInterval, statistic: "Sum" }),
			comparisonOperator: cdk.aws_cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
			threshold: 1,
			evaluationPeriods: 2,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.BREACHING,
		});

		const neoCollectionInterval = cdk.Duration.days(1);
		new cdk.aws_cloudwatch.Alarm(this, "NeoCollectionErrors", {
			alarmDescription: "The /neo collector failed. Check its logs.",
			metric: nearEarthObjectsRetrievalFunction.metricErrors({ period: neoCollectionInterval, statistic: "Sum" }),
			threshold: 1,
			evaluationPeriods: 1,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.NOT_BREACHING,
		});
		new cdk.aws_cloudwatch.Alarm(this, "NeoMissedCollections", {
			alarmDescription: "The /neo collector did not run for two collection periods.",
			metric: nearEarthObjectsRetrievalFunction.metricInvocations({ period: neoCollectionInterval, statistic: "Sum" }),
			comparisonOperator: cdk.aws_cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
			threshold: 1,
			evaluationPeriods: 2,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.BREACHING,
		});

		// SpaceCloudStack owns the launch collector, in the same account and region.
		const launchCollectionInterval = cdk.Duration.minutes(15);
		const launchCollectorMetric = (metricName: string) =>
			new cdk.aws_cloudwatch.Metric({
				namespace: "AWS/Lambda",
				metricName,
				dimensionsMap: { FunctionName: "SpaceCloudStack-GetLaunches" },
				period: launchCollectionInterval,
				statistic: "Sum",
			});
		new cdk.aws_cloudwatch.Alarm(this, "LaunchCollectionErrors", {
			alarmDescription: "The /upcomingLaunches collector failed. Check its logs.",
			metric: launchCollectorMetric("Errors"),
			threshold: 1,
			evaluationPeriods: 1,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.NOT_BREACHING,
		});
		new cdk.aws_cloudwatch.Alarm(this, "LaunchMissedCollections", {
			alarmDescription: "The /upcomingLaunches collector did not run for two collection periods.",
			metric: launchCollectorMetric("Invocations"),
			comparisonOperator: cdk.aws_cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
			threshold: 1,
			evaluationPeriods: 2,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.BREACHING,
		});
		// The launch reader publishes this when it serves an old snapshot, which
		// covers a collector run that succeeds without updating the stored object.
		new cdk.aws_cloudwatch.Alarm(this, "LaunchDataStale", {
			alarmDescription:
				"The API served launch data more than an hour old. Check when launches.json in spaceclouddatabucket " +
				"was last updated and read the launch collector's logs.",
			metric: new cdk.aws_cloudwatch.Metric({
				namespace: "SpaceBits",
				metricName: "StaleLaunchSnapshotReads",
				period: cdk.Duration.hours(1),
				statistic: "Sum",
			}),
			threshold: 1,
			// One stale hour in six is enough, so gaps between requests do not clear the alarm.
			evaluationPeriods: 6,
			datapointsToAlarm: 1,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.NOT_BREACHING,
		});

		// Key for API usage plan
		const apiKey = spaceBitsApi.addApiKey("SpaceBitsApiKey");
		spaceBitsApiUsagePlan.addApiKey(apiKey);

		addDeepSpaceFeed(this, bucket, spaceBitsApi);
		addSnapshotFeeds(this, bucket, spaceBitsApi);

		new cdk.aws_cloudwatch.Alarm(this, "ApiServerErrors", {
			alarmDescription: "The API returned at least three 5XX responses in 15 minutes. Check the API and reader logs.",
			metric: spaceBitsApi.deploymentStage.metricServerError({ period: cdk.Duration.minutes(15), statistic: "Sum" }),
			threshold: 3,
			evaluationPeriods: 1,
			treatMissingData: cdk.aws_cloudwatch.TreatMissingData.NOT_BREACHING,
		});

		addAlarmNotifications(this);
	}
}
