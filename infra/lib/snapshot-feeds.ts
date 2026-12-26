import {
	Duration,
	Stack,
	aws_apigateway as apigateway,
	aws_cloudwatch as cloudwatch,
	aws_events as events,
	aws_events_targets as targets,
	aws_iam as iam,
	aws_s3 as s3,
} from "aws-cdk-lib";
import { makeGoFunction } from "./functions/go-function";

interface SnapshotFeedProps {
	id: string;
	path: string;
	collectorAsset: string;
	readerAsset: string;
	interval: Duration;
}

export function addSnapshotFeeds(stack: Stack, bucket: s3.IBucket, api: apigateway.RestApi): void {
	addSnapshotFeed(stack, bucket, api, {
		id: "Iss",
		path: "iss",
		collectorAsset: "collectiss",
		readerAsset: "readiss",
		interval: Duration.hours(1),
	});
	addSnapshotFeed(stack, bucket, api, {
		id: "SpaceWeather",
		path: "space-weather",
		collectorAsset: "collectspaceweather",
		readerAsset: "readspaceweather",
		interval: Duration.minutes(5),
	});
	addSnapshotFeed(stack, bucket, api, {
		id: "LaunchResults",
		path: "launch-results",
		collectorAsset: "collectlaunchresults",
		readerAsset: "readlaunchresults",
		interval: Duration.hours(1),
	});
}

function addSnapshotFeed(stack: Stack, bucket: s3.IBucket, api: apigateway.RestApi, props: SnapshotFeedProps): void {
	const { id, path, collectorAsset, readerAsset, interval } = props;
	const snapshotKey = `${path}.json`;
	const environment = { BUCKET_NAME: bucket.bucketName, FILE_NAME: snapshotKey };
	const snapshotArn = bucket.arnForObjects(snapshotKey);
	// Keep delivery, queueing and runtime within the shortest collection interval.
	const maxEventAge = Duration.minutes(1);

	const collector = makeGoFunction(stack, `${id}Collector`, collectorAsset, {
		description: `Refresh the /${path} snapshot`,
		timeout: Duration.minutes(1),
		reservedConcurrentExecutions: 1,
		retryAttempts: 0,
		maxEventAge,
		environment,
	});
	collector.addToRolePolicy(
		new iam.PolicyStatement({
			actions: ["s3:GetObject", "s3:PutObject"],
			resources: [snapshotArn],
		}),
	);

	const reader = makeGoFunction(stack, `${id}Reader`, readerAsset, {
		description: `Read the published /${path} snapshot`,
		timeout: Duration.seconds(10),
		environment,
	});
	reader.addToRolePolicy(
		new iam.PolicyStatement({
			actions: ["s3:GetObject"],
			resources: [snapshotArn],
		}),
	);
	api.root.addResource(path).addMethod("GET", new apigateway.LambdaIntegration(reader), {
		apiKeyRequired: false,
	});

	const schedule = new events.Rule(stack, `${id}Collection`, {
		schedule: events.Schedule.rate(interval),
		enabled: true,
	});
	schedule.addTarget(
		new targets.LambdaFunction(collector, {
			retryAttempts: 2,
			maxEventAge,
		}),
	);

	new cloudwatch.Alarm(stack, `${id}CollectionErrors`, {
		alarmDescription: `The /${path} collector failed. Check its logs.`,
		metric: collector.metricErrors({ period: interval, statistic: "Sum" }),
		threshold: 1,
		evaluationPeriods: 1,
		treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
	});
	new cloudwatch.Alarm(stack, `${id}MissedCollections`, {
		alarmDescription: `The /${path} collector did not run for two collection periods.`,
		metric: collector.metricInvocations({ period: interval, statistic: "Sum" }),
		comparisonOperator: cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
		threshold: 1,
		evaluationPeriods: 2,
		treatMissingData: cloudwatch.TreatMissingData.BREACHING,
	});
}
