import { readFileSync } from "fs";
import { join } from "path";
import { App } from "aws-cdk-lib";
import { Deployment } from "aws-cdk-lib/aws-apigateway";
import { Match, Template } from "aws-cdk-lib/assertions";
import { SpaceRustStack } from "../lib/infra-stack";

const template = Template.fromStack(new SpaceRustStack(new App(), "SpaceRustStack"));

const collector = template.getResourceId("AWS::Lambda::Function", {
	Properties: { Environment: { Variables: { HORIZONS_CONTACT: { Ref: "HorizonsContact" } } } },
});

const peopleWriter = "GetAndStorePeopleInSpaceFunction761F90CE";
const neoWriter = "NearEarthObjectsRustFunctionCBD975C1";
const sharedRole = "SpaceBitsLambdaRoleE7812A62";
const sharedPolicy = "SpaceBitsLambdaRoleDefaultPolicyBF84134A";
const bucketName = "spaceclouddatabucket";
const neoKeyLocation = "/space_cloud/keys/nasa_api_key";

const migratedFunctions = [
	[peopleWriter, "get-and-store-people-in-space", "people_in_space.json", "s3:PutObject"],
	[neoWriter, "SpaceRustStack-retrieve-near-earth-objects-rust", "near_earth_objects.json", "s3:PutObject"],
	["RetrieveNearEarthObjectsFunctionF7FC2C9A", "SpaceRustStack-RetrieveStoredNEOJsonForApi", "near_earth_objects.json", "s3:GetObject"],
	["ReadPeopleInSpaceRustFunctionC6B1A04B", "read-people-in-space-rust", "people_in_space.json", "s3:GetObject"],
	["getUpcomingLaunchJsonForApi0BDBB953", "SpaceRustStack-get-upcoming-launch-json-for-api", "launches.json", "s3:GetObject"],
] as const;

function regionalArn(service: string, resource: string) {
	return {
		"Fn::Join": ["", [
			"arn:", { Ref: "AWS::Partition" }, `:${service}:`, { Ref: "AWS::Region" }, ":",
			{ Ref: "AWS::AccountId" }, `:${resource}`,
		]],
	};
}

test.each(migratedFunctions)("migrates %s in place with scoped permissions", (id, name, key, action) => {
	const resources = template.toJSON().Resources;
	const fn = resources[id];
	const isNeoWriter = id === neoWriter;
	expect(fn.Type).toBe("AWS::Lambda::Function");
	expect(fn.Properties).toMatchObject({
		FunctionName: name,
		Architectures: ["arm64"],
		Runtime: "provided.al2023",
		Handler: "bootstrap",
		MemorySize: 128,
		Timeout: 30,
	});
	expect(fn.Properties.Environment.Variables).toEqual({
		BUCKET_NAME: bucketName,
		FILE_NAME: key,
		...(isNeoWriter ? { KEY_LOCATION: neoKeyLocation } : {}),
	});

	const [roleId, attribute] = fn.Properties.Role["Fn::GetAtt"];
	expect(attribute).toBe("Arn");
	expect(resources[roleId]).toMatchObject({
		Type: "AWS::IAM::Role",
		Properties: {
			AssumeRolePolicyDocument: {
				Statement: [{ Action: "sts:AssumeRole", Effect: "Allow", Principal: { Service: "lambda.amazonaws.com" } }],
			},
		},
	});
	expect(resources[roleId].Properties.ManagedPolicyArns).toBeUndefined();
	expect(resources[roleId].Properties.Policies).toBeUndefined();

	const policies = template.findResources("AWS::IAM::Policy", {
		Properties: { Roles: [{ Ref: roleId }] },
	});
	const policyIds = Object.keys(policies);
	expect(policyIds).toHaveLength(1);
	expect(fn.DependsOn).toEqual(expect.arrayContaining([roleId, policyIds[0]]));
	if (isNeoWriter) {
		expect(roleId).toBe(sharedRole);
		expect(policyIds[0]).toBe(sharedPolicy);
	} else {
		expect(fn.DependsOn).not.toContain(sharedRole);
		expect(fn.DependsOn).not.toContain(sharedPolicy);
	}
	const statements = policies[policyIds[0]].Properties.PolicyDocument.Statement;
	const logGroup = `log-group:/aws/lambda/${name}`;
	const expected = [
		{ Action: "logs:CreateLogGroup", Resource: regionalArn("logs", logGroup) },
		{ Action: ["logs:CreateLogStream", "logs:PutLogEvents"], Resource: regionalArn("logs", `${logGroup}:log-stream:*`) },
		{ Action: action, Resource: { "Fn::Join": ["", ["arn:", { Ref: "AWS::Partition" }, `:s3:::${bucketName}/${key}`]] } },
	];
	if (isNeoWriter) {
		expected.push({ Action: "ssm:GetParameter", Resource: regionalArn("ssm", `parameter${neoKeyLocation}`) });
	}
	expect(statements).toHaveLength(expected.length);
	expect(statements).toEqual(expect.arrayContaining(expected.map(statement => ({ ...statement, Effect: "Allow" }))));
});

test("narrows the existing NEO writer role after the other functions migrate", () => {
	const resources = template.toJSON().Resources;
	const movingFunctions = migratedFunctions.map(([id]) => id).filter(id => id !== neoWriter);
	expect(resources[sharedRole].DependsOn).toHaveLength(movingFunctions.length);
	expect(resources[sharedRole].DependsOn).toEqual(expect.arrayContaining(movingFunctions));
	expect(resources[sharedPolicy].Properties.Roles).toEqual([{ Ref: sharedRole }]);
});

test("preserves the existing custom domain, stage, routes and authentication", () => {
	template.hasResourceProperties("AWS::ApiGateway::DomainName", { DomainName: "api.spacebits.net" });
	template.hasResourceProperties("AWS::ApiGateway::Stage", {
		StageName: "prod",
		MethodSettings: Match.arrayWith([Match.objectLike({
			HttpMethod: "*",
			ResourcePath: "/*",
			ThrottlingBurstLimit: 100,
			ThrottlingRateLimit: 50,
		})]),
	});
	for (const [path, keyRequired] of [["people", false], ["neo", true], ["upcomingLaunches", false]] as const) {
		const resource = template.getResourceId("AWS::ApiGateway::Resource", { Properties: { PathPart: path } });
		template.hasResourceProperties("AWS::ApiGateway::Method", {
			ResourceId: { Ref: resource },
			HttpMethod: "GET",
			ApiKeyRequired: keyRequired,
		});
	}
	for (const [schedule, target] of [["rate(2 hours)", peopleWriter], ["cron(0 5 * * ? *)", neoWriter]]) {
		template.hasResourceProperties("AWS::Events::Rule", {
			ScheduleExpression: schedule,
			State: "ENABLED",
			Targets: [{ Arn: { "Fn::GetAtt": [target, "Arn"] }, Id: "Target0" }],
		});
	}
});

test("compresses responses of at least 1 KiB and redeploys the API to apply it", () => {
	template.hasResourceProperties("AWS::ApiGateway::RestApi", { MinimumCompressionSize: 1024 });
	// Routes change the deployment ID too, so check that compression itself is part of it.
	const addToLogicalId = jest.spyOn(Deployment.prototype, "addToLogicalId");
	try {
		new SpaceRustStack(new App(), "SpaceRustStack");
		expect(addToLogicalId).toHaveBeenCalledWith({ minCompressionSize: 1024 });
	} finally {
		addToLogicalId.mockRestore();
	}
});

test("throttles /iss more tightly and keeps its execution logging", () => {
	const [stage] = Object.values(template.findResources("AWS::ApiGateway::Stage"));
	expect(stage.Properties.MethodSettings).toHaveLength(2);
	expect(stage.Properties.MethodSettings).toEqual(expect.arrayContaining([
		expect.objectContaining({ HttpMethod: "*", ResourcePath: "/*", LoggingLevel: "INFO" }),
		expect.objectContaining({
			HttpMethod: "GET",
			ResourcePath: "/~1iss",
			LoggingLevel: "INFO",
			ThrottlingRateLimit: 5,
			ThrottlingBurstLimit: 20,
		}),
	]));
});

test("alarms on repeated server errors from the prod stage", () => {
	const [apiName] = Object.values(template.findResources("AWS::ApiGateway::RestApi"))
		.map(({ Properties }) => Properties.Name);
	const [stageId] = Object.keys(template.findResources("AWS::ApiGateway::Stage"));
	template.hasResourceProperties("AWS::CloudWatch::Alarm", {
		Namespace: "AWS/ApiGateway",
		MetricName: "5XXError",
		Dimensions: [{ Name: "ApiName", Value: apiName }, { Name: "Stage", Value: { Ref: stageId } }],
		Statistic: "Sum",
		Period: 900,
		EvaluationPeriods: 1,
		Threshold: 3,
		ComparisonOperator: "GreaterThanOrEqualToThreshold",
		TreatMissingData: "notBreaching",
	});
});

test("budgets USD 20 a month and emails only when an address is supplied", () => {
	const subscribers = [{ SubscriptionType: "EMAIL", Address: { Ref: "AlertEmail" } }];
	const notification = (type: string, threshold: number) => ({
		Notification: {
			NotificationType: type,
			Threshold: threshold,
			ThresholdType: "PERCENTAGE",
			ComparisonOperator: "GREATER_THAN",
		},
		Subscribers: subscribers,
	});
	template.resourceCountIs("AWS::Budgets::Budget", 1);
	template.hasResource("AWS::Budgets::Budget", {
		Condition: "AlertEmailProvided",
		Properties: {
			Budget: Match.exact({ BudgetType: "COST", TimeUnit: "MONTHLY", BudgetLimit: { Amount: 20, Unit: "USD" } }),
			NotificationsWithSubscribers: [notification("ACTUAL", 80), notification("FORECASTED", 100)],
		},
	});
});

test("keeps the older functions' logs for a week", () => {
	const retention = Object.values(template.findResources("Custom::LogRetention"));
	expect(retention).toHaveLength(migratedFunctions.length);
	for (const { Properties } of retention) {
		expect(Properties.RetentionInDays).toBe(7);
	}
});

test("monitors errors and missed invocations of the people collector", () => {
	const metric = {
		Namespace: "AWS/Lambda",
		Dimensions: [{ Name: "FunctionName", Value: { Ref: peopleWriter } }],
		Period: 7200,
		Statistic: "Sum",
		Threshold: 1,
	};
	template.hasResourceProperties("AWS::CloudWatch::Alarm", {
		...metric,
		MetricName: "Errors",
		ComparisonOperator: "GreaterThanOrEqualToThreshold",
		EvaluationPeriods: 1,
		TreatMissingData: "notBreaching",
	});
	template.hasResourceProperties("AWS::CloudWatch::Alarm", {
		...metric,
		MetricName: "Invocations",
		ComparisonOperator: "LessThanThreshold",
		EvaluationPeriods: 2,
		TreatMissingData: "breaching",
	});
});

// SpaceCloudStack is a Go app, so read the launch collector's name from its source.
const spaceCloudSource = readFileSync(join(__dirname, "../../spacecloud/infra/infra.go"), "utf8");
const spaceCloudStackName = spaceCloudSource.match(/SpaceCloudInfraStack\(app, "([^"]+)"/)?.[1];
const launchWriterSuffix = spaceCloudSource.match(/FunctionName:\s+jsii\.String\(\*stack\.StackName\(\) \+ "([^"]+)"\)/)?.[1];

describe.each([
	{ feed: "neo", functionName: { Ref: neoWriter }, period: 86400 },
	{ feed: "upcomingLaunches", functionName: `${spaceCloudStackName}${launchWriterSuffix}`, period: 900 },
])("/$feed collector alarms", ({ functionName, period }) => {
	const metric = {
		Namespace: "AWS/Lambda",
		Dimensions: [{ Name: "FunctionName", Value: functionName }],
		Period: period,
		Statistic: "Sum",
		Threshold: 1,
	};

	test("monitors errors", () => {
		template.hasResourceProperties("AWS::CloudWatch::Alarm", {
			...metric,
			MetricName: "Errors",
			ComparisonOperator: "GreaterThanOrEqualToThreshold",
			EvaluationPeriods: 1,
			TreatMissingData: "notBreaching",
		});
	});

	test("monitors missed invocations", () => {
		template.hasResourceProperties("AWS::CloudWatch::Alarm", {
			...metric,
			MetricName: "Invocations",
			ComparisonOperator: "LessThanThreshold",
			EvaluationPeriods: 2,
			TreatMissingData: "breaching",
		});
	});
});

test("alarms when the API serves stale launch data", () => {
	template.hasResourceProperties("AWS::CloudWatch::Alarm", {
		Namespace: "SpaceBits",
		MetricName: "StaleLaunchSnapshotReads",
		Dimensions: Match.absent(),
		Statistic: "Sum",
		Period: 3600,
		EvaluationPeriods: 6,
		DatapointsToAlarm: 1,
		Threshold: 1,
		ComparisonOperator: "GreaterThanOrEqualToThreshold",
		TreatMissingData: "notBreaching",
	});
});

test("sends every alarm to one shared, unencrypted topic", () => {
	const topics = Object.entries(template.findResources("AWS::SNS::Topic"));
	expect(topics).toHaveLength(1);
	const [topicId, topic] = topics[0];
	expect(topic.Properties?.KmsMasterKeyId).toBeUndefined();

	const alarms = Object.entries(template.findResources("AWS::CloudWatch::Alarm"));
	expect(alarms.length).toBeGreaterThan(0);
	for (const [id, { Properties }] of alarms) {
		expect([id, Properties.AlarmActions]).toEqual([id, [{ Ref: topicId }]]);
		expect(Properties.OKActions).toBeUndefined();
		expect(Properties.InsufficientDataActions).toBeUndefined();
	}
});

test("subscribes the alert address only when one is supplied", () => {
	template.hasParameter("AlertEmail", { Type: "String", Default: "", NoEcho: true });
	template.hasCondition("AlertEmailProvided", {
		"Fn::Not": [{ "Fn::Equals": [{ Ref: "AlertEmail" }, ""] }],
	});
	const [topicId] = Object.keys(template.findResources("AWS::SNS::Topic"));
	template.resourceCountIs("AWS::SNS::Subscription", 1);
	template.hasResource("AWS::SNS::Subscription", {
		Condition: "AlertEmailProvided",
		Properties: { Protocol: "email", Endpoint: { Ref: "AlertEmail" }, TopicArn: { Ref: topicId } },
	});

	// CloudFormation matches the allowed pattern against the whole value.
	const pattern = new RegExp(`^(?:${template.toJSON().Parameters.AlertEmail.AllowedPattern})$`);
	for (const value of ["", "someone@example.com"]) {
		expect(pattern.test(value)).toBe(true);
	}
	for (const value of ["someone", "someone@", "two words@example.com", "someone@example.com\n"]) {
		expect(pattern.test(value)).toBe(false);
	}
});

test("publishes deep space as a public read-only route with CORS", () => {
	const resource = template.getResourceId("AWS::ApiGateway::Resource", {
		Properties: { PathPart: "deep-space" },
	});
	const reader = template.getResourceId("AWS::Lambda::Function", {
		Properties: {
			Environment: { Variables: { FILE_NAME: "deep-space.json", HORIZONS_CONTACT: Match.absent() } },
			Handler: "bootstrap",
			Runtime: "provided.al2023",
		},
	});
	template.hasResourceProperties("AWS::ApiGateway::Method", {
		ResourceId: { Ref: resource },
		HttpMethod: "GET",
		AuthorizationType: "NONE",
		ApiKeyRequired: false,
		Integration: {
			Type: "AWS_PROXY",
			Uri: { "Fn::Join": ["", Match.arrayWith([{ "Fn::GetAtt": [reader, "Arn"] }])] },
		},
	});
	template.hasResourceProperties("AWS::ApiGateway::Method", {
		ResourceId: { Ref: resource },
		HttpMethod: "OPTIONS",
		Integration: {
			IntegrationResponses: Match.arrayWith([Match.objectLike({
				ResponseParameters: { "method.response.header.Access-Control-Allow-Origin": "'*'" },
			})]),
		},
	});
});

test("serializes collection and keeps the UTC schedule disabled without contact configuration", () => {
	template.hasParameter("HorizonsContact", { Default: "" });
	template.hasCondition("DeepSpaceCollectionEnabled", {
		"Fn::Not": [{ "Fn::Equals": [{ Ref: "HorizonsContact" }, ""] }],
	});
	template.hasResourceProperties("AWS::Lambda::Function", {
		Architectures: ["arm64"],
		Handler: "bootstrap",
		ReservedConcurrentExecutions: 1,
		Runtime: "provided.al2023",
		Timeout: 60,
		Environment: {
			Variables: {
				BUCKET_NAME: "spaceclouddatabucket",
				FILE_NAME: "deep-space.json",
				HORIZONS_CONTACT: { Ref: "HorizonsContact" },
			},
		},
	});
	template.hasResourceProperties("AWS::Events::Rule", {
		ScheduleExpression: "cron(15 0 * * ? *)",
		State: { "Fn::If": ["DeepSpaceCollectionEnabled", "ENABLED", "DISABLED"] },
		Targets: [{
			Arn: { "Fn::GetAtt": [collector, "Arn"] },
			Id: "Target0",
			RetryPolicy: { MaximumEventAgeInSeconds: 600, MaximumRetryAttempts: 2 },
		}],
	});
	template.hasResourceProperties("AWS::Lambda::EventInvokeConfig", {
		FunctionName: { Ref: collector },
		MaximumEventAgeInSeconds: 600,
		MaximumRetryAttempts: 0,
	});
	template.hasResource("AWS::CloudWatch::Alarm", {
		Condition: Match.absent(),
		Properties: {
			MetricName: "Invocations",
			TreatMissingData: { "Fn::If": ["DeepSpaceCollectionEnabled", "breaching", "notBreaching"] },
		},
	});
});

test("scopes the collector and reader to their own S3 snapshot", () => {
	const snapshotArn = {
		"Fn::Join": ["", ["arn:", { Ref: "AWS::Partition" }, ":s3:::spaceclouddatabucket/deep-space.json"]],
	};
	const policies = template.findResources("AWS::IAM::Policy");
	const deepSpacePolicies = Object.entries(policies).filter(([name]) => name.startsWith("DeepSpace"));
	const s3Statements = Object.fromEntries(deepSpacePolicies.map(([name, policy]) => [
		name.startsWith("DeepSpaceCollector") ? "collector" : "reader",
		policy.Properties.PolicyDocument.Statement.filter((statement: { Action: string | string[] }) =>
			[statement.Action].flat().some(action => action.startsWith("s3:"))),
	]));
	expect(s3Statements).toEqual({
		collector: [{ Action: ["s3:GetObject", "s3:PutObject"], Effect: "Allow", Resource: snapshotArn }],
		reader: [{ Action: "s3:GetObject", Effect: "Allow", Resource: snapshotArn }],
	});
});

describe.each([
	{ path: "iss", schedule: "rate(1 hour)", period: 3600, retries: 0, eventAge: 60 },
	{ path: "space-weather", schedule: "rate(5 minutes)", period: 300, retries: 0, eventAge: 60 },
	{ path: "launch-results", schedule: "cron(15 * * * ? *)", period: 3600, retries: 2, eventAge: 600 },
	{ path: "upcoming-launches", schedule: "rate(15 minutes)", period: 900, retries: 0, eventAge: 60 },
])("/$path", ({ path, schedule, period, retries, eventAge }) => {
	const snapshotKey = `${path}.json`;
	const functionProperties = {
		Architectures: ["arm64"],
		Handler: "bootstrap",
		Runtime: "provided.al2023",
		Environment: { Variables: Match.exact({ BUCKET_NAME: bucketName, FILE_NAME: snapshotKey }) },
	};
	const collectorId = template.getResourceId("AWS::Lambda::Function", {
		Properties: { ...functionProperties, ReservedConcurrentExecutions: 1, Timeout: 60 },
	});
	const readerId = template.getResourceId("AWS::Lambda::Function", {
		Properties: { ...functionProperties, ReservedConcurrentExecutions: Match.absent(), Timeout: 10 },
	});

	test("exposes a public GET to the snapshot reader and inherits CORS", () => {
		const resource = template.getResourceId("AWS::ApiGateway::Resource", { Properties: { PathPart: path } });
		const methods = template.findResources("AWS::ApiGateway::Method", {
			Properties: { ResourceId: { Ref: resource } },
		});
		expect(Object.values(methods).map(({ Properties }) => Properties.HttpMethod).sort()).toEqual(["GET", "OPTIONS"]);
		template.hasResourceProperties("AWS::ApiGateway::Method", {
			ResourceId: { Ref: resource },
			HttpMethod: "GET",
			AuthorizationType: "NONE",
			ApiKeyRequired: false,
			Integration: {
				Type: "AWS_PROXY",
				Uri: { "Fn::Join": ["", Match.arrayWith([{ "Fn::GetAtt": [readerId, "Arn"] }])] },
			},
		});
		template.hasResourceProperties("AWS::ApiGateway::Method", {
			ResourceId: { Ref: resource },
			HttpMethod: "OPTIONS",
			Integration: {
				IntegrationResponses: Match.arrayWith([Match.objectLike({
					ResponseParameters: { "method.response.header.Access-Control-Allow-Origin": "'*'" },
				})]),
			},
		});
	});

	test("runs the collector with bounded retries and monitors failures and missed invocations", () => {
		template.hasResourceProperties("AWS::Events::Rule", {
			ScheduleExpression: schedule,
			State: "ENABLED",
			Targets: [{
				Arn: { "Fn::GetAtt": [collectorId, "Arn"] },
				Id: "Target0",
				RetryPolicy: { MaximumEventAgeInSeconds: 60, MaximumRetryAttempts: 2 },
			}],
		});
		template.hasResourceProperties("AWS::Lambda::EventInvokeConfig", {
			FunctionName: { Ref: collectorId },
			MaximumEventAgeInSeconds: eventAge,
			MaximumRetryAttempts: retries,
		});
		const metric = {
			Namespace: "AWS/Lambda",
			Dimensions: [{ Name: "FunctionName", Value: { Ref: collectorId } }],
			Period: period,
			Statistic: "Sum",
			Threshold: 1,
		};
		if (retries === 0) {
			template.hasResourceProperties("AWS::CloudWatch::Alarm", {
				...metric,
				MetricName: "Errors",
				ComparisonOperator: "GreaterThanOrEqualToThreshold",
				EvaluationPeriods: 1,
				TreatMissingData: "notBreaching",
			});
		}
		template.hasResourceProperties("AWS::CloudWatch::Alarm", {
			...metric,
			MetricName: "Invocations",
			ComparisonOperator: "LessThanThreshold",
			EvaluationPeriods: 2,
			TreatMissingData: "breaching",
		});
	});

	if (retries > 0) {
		test("alarms only after two runs in a row fail every attempt", () => {
			// The logical ID is unchanged, so the deployed alarm updates in place.
			const alarm = template.toJSON().Resources.LaunchResultsCollectionErrors3D49E3A9;
			expect(alarm.Properties).toMatchObject({
				Namespace: "AWS/Lambda",
				MetricName: "AsyncEventsDropped",
				Dimensions: [{ Name: "FunctionName", Value: { Ref: collectorId } }],
				Statistic: "Sum",
				Period: period,
				ComparisonOperator: "GreaterThanOrEqualToThreshold",
				Threshold: 1,
				EvaluationPeriods: 2,
				EvaluationWindow: { WallClockWindow: {} },
				TreatMissingData: "notBreaching",
			});
			expect(alarm.Properties.DatapointsToAlarm).toBeUndefined();
			const errorAlarms = template.findResources("AWS::CloudWatch::Alarm", {
				Properties: { MetricName: "Errors", Dimensions: [{ Name: "FunctionName", Value: { Ref: collectorId } }] },
			});
			expect(errorAlarms).toEqual({});
		});
	}

	test("limits both roles to the feed's snapshot and only the collector can write", () => {
		const resources = template.toJSON().Resources;
		const snapshotArn = {
			"Fn::Join": ["", ["arn:", { Ref: "AWS::Partition" }, `:s3:::${bucketName}/${snapshotKey}`]],
		};
		for (const [functionId, expectedAction] of [
			[collectorId, ["s3:GetObject", "s3:PutObject"]],
			[readerId, "s3:GetObject"],
		] as const) {
			const [roleId] = resources[functionId].Properties.Role["Fn::GetAtt"];
			expect(resources[roleId].Properties).toMatchObject({
				AssumeRolePolicyDocument: {
					Statement: [{ Action: "sts:AssumeRole", Effect: "Allow", Principal: { Service: "lambda.amazonaws.com" } }],
				},
			});
			expect(resources[roleId].Properties.ManagedPolicyArns).toBeUndefined();
			expect(resources[roleId].Properties.Policies).toBeUndefined();
			const policies = template.findResources("AWS::IAM::Policy", { Properties: { Roles: [{ Ref: roleId }] } });
			const statements = Object.values(policies).flatMap(({ Properties }) => Properties.PolicyDocument.Statement);
			const s3Statements = statements.filter(({ Action }) => [Action].flat().some(action => action.startsWith("s3:")));
			expect(s3Statements).toEqual([{ Action: expectedAction, Effect: "Allow", Resource: snapshotArn }]);
		}
	});
});
