# SpaceBits backend features

For every new backend feature, create a corresponding frontend implementation issue in [jslow421/spacebits-web-next](https://github.com/jslow421/spacebits-web-next/issues) before handing off the work. If an issue already covers that feature, update it instead of creating a duplicate. Track each feature separately even when one backend PR ships several features.

- Describe the visitor's goal and the expected homepage or page behavior.
- Include the API route, authentication, data contract or example, units, timestamps, freshness rules and unavailable states. Link the backend contract and PR when available.
- Give testable acceptance criteria, including accessibility, failure handling and rollout dependencies. Make it clear when the backend is awaiting deployment.
- Link each web issue in the backend PR and completion report. Verify the links and reconcile the issue with the final contract. If issue creation is blocked, report the missing handoff explicitly.

This handoff applies to new features. Routine maintenance, bug fixes and infrastructure-only changes do not require a new web issue.
