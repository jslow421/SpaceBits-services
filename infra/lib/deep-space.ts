import {
	CfnCondition,
	CfnParameter,
	Duration,
	Fn,
	Stack,
	aws_apigateway as apigateway,
	aws_cloudwatch as cloudwatch,
	aws_events as events,
	aws_events_targets as targets,
	aws_iam as iam,
	aws_s3 as s3,
} from "aws-cdk-lib";
import { makeGoFunction } from "./functions/go-function";

const snapshotKey = "deep-space.json";

export function addDeepSpaceFeed(stack: Stack, bucket: s3.IBucket, api: apigateway.RestApi): void {
	const contact = new CfnParameter(stack, "HorizonsContact", {
		type: "String",
		default: "",
		allowedPattern: "(?:|[^\\s@()]+@[^\\s@()]+|https://[^\\s()]+)",
		maxLength: 256,
		description: "Public email or HTTPS URL for JPL Horizons User-Agent. Leave empty to pause collection.",
	});
	const collectionEnabled = new CfnCondition(stack, "DeepSpaceCollectionEnabled", {
		expression: Fn.conditionNot(Fn.conditionEquals(contact.valueAsString, "")),
	});
	const environment = { BUCKET_NAME: bucket.bucketName, FILE_NAME: snapshotKey };

	const collector = makeGoFunction(stack, "DeepSpaceCollector", "collectdeepspace", {
		description: "Refresh Voyager and New Horizons estimates from JPL Horizons",
		timeout: Duration.seconds(60),
		reservedConcurrentExecutions: 1,
		retryAttempts: 0,
		maxEventAge: Duration.minutes(10),
		environment: { ...environment, HORIZONS_CONTACT: contact.valueAsString },
	});
	collector.addToRolePolicy(new iam.PolicyStatement({
		actions: ["s3:GetObject", "s3:PutObject"],
		resources: [bucket.arnForObjects(snapshotKey)],
	}));

	const reader = makeGoFunction(stack, "DeepSpaceReader", "readdeepspace", {
		description: "Read the published JPL Horizons snapshot",
		timeout: Duration.seconds(10),
		environment,
	});
	reader.addToRolePolicy(new iam.PolicyStatement({
		actions: ["s3:GetObject"],
		resources: [bucket.arnForObjects(snapshotKey)],
	}));
	api.root.addResource("deep-space").addMethod("GET", new apigateway.LambdaIntegration(reader), {
		apiKeyRequired: false,
	});

	const schedule = new events.Rule(stack, "DeepSpaceDailyCollection", {
		schedule: events.Schedule.cron({ hour: "0", minute: "15" }),
	});
	(schedule.node.defaultChild as events.CfnRule).state =
		Fn.conditionIf(collectionEnabled.logicalId, "ENABLED", "DISABLED").toString();
	schedule.addTarget(new targets.LambdaFunction(collector, {
		retryAttempts: 2,
		maxEventAge: Duration.minutes(10),
	}));

	new cloudwatch.Alarm(stack, "DeepSpaceCollectionErrors", {
		alarmDescription: "The Deep Space collector failed to refresh at least one estimate. Check its logs.",
		metric: collector.metricErrors({ period: Duration.days(1), statistic: "Sum" }),
		threshold: 1,
		evaluationPeriods: 1,
		treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
	});
	const missedCollections = new cloudwatch.Alarm(stack, "DeepSpaceMissedCollections", {
		alarmDescription: "The Deep Space collector did not run for two daily periods.",
		metric: collector.metricInvocations({ period: Duration.days(1), statistic: "Sum" }),
		comparisonOperator: cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD,
		threshold: 1,
		evaluationPeriods: 2,
		treatMissingData: cloudwatch.TreatMissingData.BREACHING,
	});
	(missedCollections.node.defaultChild as cloudwatch.CfnAlarm).treatMissingData =
		Fn.conditionIf(collectionEnabled.logicalId, "breaching", "notBreaching").toString();
}
