import { App } from "aws-cdk-lib";
import { Match, Template } from "aws-cdk-lib/assertions";
import { SpaceRustStack } from "../lib/infra-stack";

const template = Template.fromStack(new SpaceRustStack(new App(), "SpaceRustStack"));

const collector = template.getResourceId("AWS::Lambda::Function", {
	Properties: { Environment: { Variables: { HORIZONS_CONTACT: { Ref: "HorizonsContact" } } } },
});

test("preserves existing Lambda logical IDs and physical names", () => {
	const existingFunctions = {
		GetAndStorePeopleInSpaceFunction761F90CE: "get-and-store-people-in-space",
		NearEarthObjectsRustFunctionCBD975C1: "SpaceRustStack-retrieve-near-earth-objects-rust",
		RetrieveNearEarthObjectsFunctionF7FC2C9A: "SpaceRustStack-RetrieveStoredNEOJsonForApi",
		ReadPeopleInSpaceRustFunctionC6B1A04B: "read-people-in-space-rust",
		getUpcomingLaunchJsonForApi0BDBB953: "SpaceRustStack-get-upcoming-launch-json-for-api",
	};
	for (const [logicalId, functionName] of Object.entries(existingFunctions)) {
		expect(template.getResourceId("AWS::Lambda::Function", {
			Properties: { FunctionName: functionName },
		})).toBe(logicalId);
	}
});

test("preserves the existing custom domain, stage, routes and authentication", () => {
	template.hasResourceProperties("AWS::ApiGateway::DomainName", { DomainName: "api.spacebits.net" });
	template.hasResourceProperties("AWS::ApiGateway::Stage", {
		StageName: "prod",
		MethodSettings: Match.arrayWith([Match.objectLike({
			ThrottlingBurstLimit: 100,
			ThrottlingRateLimit: 1000,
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
	template.hasResourceProperties("AWS::Events::Rule", { ScheduleExpression: "rate(2 hours)" });
	template.hasResourceProperties("AWS::Events::Rule", { ScheduleExpression: "cron(0 5 * * ? *)" });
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
