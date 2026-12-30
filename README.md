# SpaceBits services

Scheduled AWS Lambda functions write JSON snapshots to S3. API Gateway readers serve those snapshots at `api.spacebits.net`. The public site is maintained separately.

| Feed | GET route | Writer | Reader |
|---|---|---|---|
| Upcoming launches (RocketLaunch.Live) | `/upcomingLaunches` | Go | Go |
| [Upcoming launches (Launch Library 2)](docs/plans/upcoming-launches.md) | `/upcoming-launches` | Go | Go |
| Near-Earth objects | `/neo` (API key) | Go | Go |
| People in space | `/people` | Go | Go |
| [Deep Space Explorer](docs/plans/deep-space-explorer.md) | `/deep-space` | Go | Go |
| [ISS trajectory](docs/plans/iss.md) | `/iss` | Go | Go |
| [Space weather and aurora](docs/plans/space-weather.md) | `/space-weather` | Go | Go |
| [Launch results](docs/plans/launch-results.md) | `/launch-results` | Go | Go |

The ISS and space weather feeds are public and require no location parameters. The ISS collector checks NASA hourly for a new trajectory. The space weather collector checks NOAA every five minutes for geomagnetic activity and aurora predictions. Use the timestamps in each feed to determine which predictions still apply. A successful fetch can return older source data.

For each new backend feature, [file a frontend implementation issue](AGENTS.md) in the web repository and link it in the backend PR.

The active [Space Cloud sources](https://github.com/jslow421/spacecloud/tree/86737c32b97b97f08592c044b419d3633cd5a9a4) are incorporated here under the same MIT license. The Go CDK app in `spacecloud/infra` still owns **SpaceCloudStack**, including the shared bucket and launch writer. The TypeScript CDK app in `infra` still owns **SpaceRustStack**, including the API. The original stack and function names keep the deployed resources stable. See the [Go migration and rollback checklist](docs/plans/go-consolidation.md) before releasing the five ported functions.

## API limits, caching and monitoring

Each method allows 50 requests per second with a burst of 100, except `GET /iss`, which allows 5 with a burst of 20. `GET /neo` is also limited by its API key usage plan. Responses of 1 KiB or more are compressed for clients that accept it. Successful reader responses allow clients to cache them for five minutes (`/space-weather` for one). Error responses are not cached.

`/upcomingLaunches` includes `collected_at` (RFC 3339, UTC) when known. It is when the data was last fetched, not when the provider last changed it. Serving data more than an hour old raises the `LaunchDataStale` alarm, which can only fire while the API is being read.

A CloudWatch alarm fires when the API returns at least three 5XX responses in 15 minutes. An account-wide AWS Budgets cost budget of USD 20 a month emails the [alarm address](#alarm-email) when actual spend passes 80% and when forecast spend passes 100%. The budget exists only when an address is set.

## Local checks

Use Go 1.26, Node.js 22, npm, Bash and jq. Go tests use recorded responses and require no AWS account or JPL access. Build the Lambda packages before synthesizing their stacks.

```sh
(cd functions && go test -mod=readonly ./... && go vet -mod=readonly ./...)
make -C functions go
(cd infra && npm ci && npm run build -- --noEmit && npm test -- --runInBand && npm run cdk -- synth SpaceRustStack --no-lookups --quiet)
(cd spacecloud/infra && go test -mod=readonly ./... && ../../infra/node_modules/.bin/cdk synth SpaceCloudStack --no-lookups --quiet)
bash scripts/test-deploy-checked-assembly.sh infra/cdk.out spacecloud/infra/cdk.out
```

The Go build emits sixteen static Linux ARM64 `bootstrap` binaries. The RocketLaunch.Live collector goes to `spacecloud/out/collect_launches`. The fifteen API stack functions, including both Launch Library 2 schedule functions, go to `functions/out`. The NEO collector keeps its historical output directory `readnearearthobjects`.

The people collector combines current human spaceflight and expedition data from [Launch Library 2 by The Space Devs](https://thespacedevs.com/llapi). Each person in `/people` has a `name` and `craft`, plus these fields when known: `agency`, `nationality`, `days_in_space` (whole days across all flights as of `update_time`) and `launched_at` (RFC 3339 launch time of the current flight). CloudWatch alarms cover people, NEO and launch collector errors and missed invocations. The launch alarms live in SpaceRustStack and refer to the launch function by name. Every alarm in SpaceRustStack sends an [email notification](#alarm-email). The NEO collector uses [NASA NeoWs](https://api.nasa.gov/) with the encrypted SSM parameter named by `KEY_LOCATION`. The three migrated readers return a retryable 503 if a snapshot is missing or invalid.

## GitHub Actions

[Backend CI](.github/workflows/backend-ci.yml) checks pull requests into `main` and pushes to `main`. Only successful main pushes produce release candidates. Each candidate contains both synthesized CDK assemblies with the tested binaries. GitHub keeps these artifacts for 14 days. CI has no AWS deployment credentials.

[Backend deploy](.github/workflows/backend-deploy.yml) starts automatically after a successful **Backend CI** push build on `main`. It verifies the workflow, repository, event, branch, commit and run attempt before using the corresponding release artifact. Pull requests cannot trigger a production release.

Open the **Backend deploy** run in GitHub Actions and review the pending `production` deployment. One approval covers both stacks. After approval the job rechecks the build and deploys **SpaceCloudStack** first, then **SpaceRustStack**, using the checked assemblies without rebuilding them.

Automatic releases and manual retries share one production queue. Each stack update checks that the build still matches `main`. An update in progress can finish if `main` advances. A failed first stack or a stale commit stops the second update. A failure in the second stack leaves the completed first stack in place.

The [release script](scripts/deploy-checked-assembly.sh) blocks removals and replacements except for API Gateway deployment rotation. CloudFormation can also flag a resource for conditional replacement when a dependency changes. The script permits CDK analytics metadata updates and narrowly scoped ARN references in log retention and Lambda permissions when the referenced function or event rule updates in place. Other conditional replacements stop the release for investigation. The workflow executes the inspected change set by ARN and waits for the stack update.

### One-time production setup

Restrict the GitHub `production` environment to the `main` branch and require a reviewer to approve the production job. Configure these **environment variables** in GitHub.

| Name | Value |
|---|---|
| `AWS_ACCOUNT_ID` | Twelve-digit account that owns the two existing stacks |
| `AWS_REGION` | `us-east-1` for the current Space Cloud stack and API certificate |
| `AWS_DEPLOY_ROLE_ARN` | Release role that trusts this repository's protected environment via OIDC |
| `HORIZONS_CONTACT` | Public, maintained email or HTTPS contact URL for the JPL User-Agent. An empty value pauses collection on the next API stack release. |

Follow [GitHub's AWS OIDC guidance](https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/oidc-in-aws). Restrict the role trust to audience `sts.amazonaws.com` and the exact subject for this repository's `production` environment. Check whether the repository uses immutable IDs in its subject. No long-lived AWS keys are needed. Verify the [CDK bootstrap roles](https://docs.aws.amazon.com/cdk/v2/guide/bootstrapping-env.html) exist in the intended account and region. Limit the release role to the required CDK deployment and asset publishing roles and permission to describe the target stacks, list and inspect change sets and execute the approved change sets for those stacks.

Before switching writers, check for duplicate triggers and follow the [cutover checklist](docs/plans/go-consolidation.md#cutover). The release script requires the existing bucket or API in the template and checks that stack termination protection matches AWS. If a protected stack differs, preserve its protection in CDK before retrying.

To retry a single stack, manually run **Backend deploy** on `main`, choose the stack and enter the run ID from the successful **Backend CI** push build for the current commit. If the artifact expired, rerunning CI on the current `main` commit starts another automatic release of both stacks on success.

### Alarm email

Add the recipient as an **environment secret** named `ALERT_EMAIL` in `production`. Use a secret, not a variable, so GitHub masks the address in workflow logs. Each alarm emails it when it enters `ALARM`. The monthly budget emails it directly, without a confirmation step. After the first release with the secret, AWS sends a one-time confirmation email. Follow its link within 48 hours to start receiving alerts. Without the secret, no subscription is created, and removing it later keeps the existing subscription. The release check blocks changing the address once subscribed, and changing the address or the alert thresholds once the budget exists. The CloudFormation deployment role needs permission to create and modify budgets.

If the confirmation link expired (48 hours) or someone unsubscribed, use **Request confirmation** in the SNS console while the subscription is pending, or run `aws sns subscribe` with the same address on the alarm topic.

Alarms already in `ALARM` send nothing until they change state.

## Explorer operations

The collector requests Voyager 1, Voyager 2 and New Horizons in sequence at 00:15 UTC for that day's midnight epoch. Only the verified JPL Horizons API v1.2 format is accepted. The collector publishes `deep-space.json` with conditional writes and keeps previously valid values if an individual request fails. A partial refresh reports a Lambda error after saving the successful estimates. Check the collector error and missed-invocation alarms and inspect logs before retrying. For a malformed stored object, restore the last validated snapshot before resuming.

The reader returns 503 and a retry interval before the first valid snapshot or if storage fails. A 200 response may contain older timestamps or a null estimate. Follow the [API contract and freshness rules](docs/plans/deep-space-explorer.md#when-data-is-missing) when consuming the data.
