import * as cdk from "aws-cdk-lib";
import * as iam from "aws-cdk-lib/aws-iam";

export function createLambdaRole(stack: cdk.Stack, id: string, functionName: string): iam.Role {
	const role = new iam.Role(stack, id, {
		assumedBy: new iam.ServicePrincipal("lambda.amazonaws.com"),
	});
	const logGroupArn = stack.formatArn({
		service: "logs",
		resource: "log-group",
		resourceName: `/aws/lambda/${functionName}`,
		arnFormat: cdk.ArnFormat.COLON_RESOURCE_NAME,
	});
	role.addToPolicy(new iam.PolicyStatement({
		actions: ["logs:CreateLogGroup"],
		resources: [logGroupArn],
	}));
	role.addToPolicy(new iam.PolicyStatement({
		actions: ["logs:CreateLogStream", "logs:PutLogEvents"],
		resources: [`${logGroupArn}:log-stream:*`],
	}));
	return role;
}
