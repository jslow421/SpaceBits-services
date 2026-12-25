import { RemovalPolicy, Stack, aws_iam as iam, aws_lambda as lambda, aws_logs as logs } from "aws-cdk-lib";

export function makeGoFunction(
	stack: Stack,
	id: string,
	asset: string,
	props: Omit<lambda.FunctionProps, "runtime" | "architecture" | "code" | "handler" | "logGroup" | "role">,
): lambda.Function {
	const role = new iam.Role(stack, `${id}Role`, {
		assumedBy: new iam.ServicePrincipal("lambda.amazonaws.com"),
	});
	const logGroup = new logs.LogGroup(stack, `${id}Logs`, {
		retention: logs.RetentionDays.ONE_WEEK,
		removalPolicy: RemovalPolicy.RETAIN,
	});
	logGroup.grantWrite(role);
	return new lambda.Function(stack, id, {
		...props,
		role,
		logGroup,
		runtime: lambda.Runtime.PROVIDED_AL2023,
		architecture: lambda.Architecture.ARM_64,
		code: lambda.Code.fromAsset(`../functions/out/${asset}`),
		handler: "bootstrap",
	});
}
