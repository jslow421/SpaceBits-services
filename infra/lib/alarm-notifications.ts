import {
	CfnCondition,
	CfnParameter,
	Fn,
	Stack,
	aws_budgets as budgets,
	aws_cloudwatch as cloudwatch,
	aws_cloudwatch_actions as actions,
	aws_sns as sns,
} from "aws-cdk-lib";

// Call after every alarm is defined; only alarms that already exist are wired up.
export function addAlarmNotifications(stack: Stack): void {
	const email = new CfnParameter(stack, "AlertEmail", {
		type: "String",
		default: "",
		noEcho: true,
		allowedPattern: "(?:|[^\\s@]+@[^\\s@]+)",
		constraintDescription: "Must be empty or an email address.",
		maxLength: 256,
		description: "Email address for alarm and budget notifications. Leave empty to create no subscription or budget.",
	});
	const emailProvided = new CfnCondition(stack, "AlertEmailProvided", {
		expression: Fn.conditionNot(Fn.conditionEquals(email.valueAsString, "")),
	});

	// CloudWatch cannot publish to a topic encrypted with the AWS managed SNS key.
	const topic = new sns.Topic(stack, "AlarmTopic");
	const subscription = new sns.CfnSubscription(stack, "AlarmEmailSubscription", {
		topicArn: topic.topicArn,
		protocol: "email",
		endpoint: email.valueAsString,
	});
	subscription.cfnOptions.condition = emailProvided;

	// No cost filters, so this covers the whole account.
	const subscribers = [{ subscriptionType: "EMAIL", address: email.valueAsString }];
	const budget = new budgets.CfnBudget(stack, "MonthlyCostBudget", {
		budget: { budgetType: "COST", timeUnit: "MONTHLY", budgetLimit: { amount: 20, unit: "USD" } },
		notificationsWithSubscribers: [
			{ notificationType: "ACTUAL", threshold: 80 },
			{ notificationType: "FORECASTED", threshold: 100 },
		].map(notification => ({
			notification: { ...notification, comparisonOperator: "GREATER_THAN", thresholdType: "PERCENTAGE" },
			subscribers,
		})),
	});
	budget.cfnOptions.condition = emailProvided;

	const notify = new actions.SnsAction(topic);
	for (const construct of stack.node.findAll()) {
		if (construct instanceof cloudwatch.Alarm) {
			construct.addAlarmAction(notify);
		}
	}
}
