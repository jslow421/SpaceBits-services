# SpaceBits services

Scheduled AWS Lambda functions write JSON snapshots to S3. API Gateway readers serve those snapshots at `api.spacebits.net`. The public site is maintained separately.

| Feed | GET route | Writer | Reader |
|---|---|---|---|
| Upcoming launches | `/upcomingLaunches` | Go | Rust |
| Near-Earth objects | `/neo` (API key) | Rust | Rust |
| People in space | `/people` | Rust | Rust |
| [Deep Space Explorer](docs/plans/deep-space-explorer.md) | `/deep-space` | Go | Go |

The active [Space Cloud sources](https://github.com/jslow421/spacecloud/tree/86737c32b97b97f08592c044b419d3633cd5a9a4) are incorporated here under the same MIT license. The Go CDK app in `spacecloud/infra` still owns **SpaceCloudStack**, including the shared bucket and launch writer. The TypeScript CDK app in `infra` still owns **SpaceRustStack**, including the API. The [migration plan](docs/plans/go-consolidation.md) covers the remaining five Rust ports and rollback.

## Local checks

Use Go 1.26, Node.js 22, npm, Bash and jq. Go tests use recorded responses and require no AWS account or JPL access. Build the Lambda packages before synthesizing their stacks.

```sh
(cd functions && go test -mod=readonly ./... && go vet -mod=readonly ./...)
make -C functions go
bash scripts/test-deploy-checked-assembly.sh
(cd infra && npm ci)
(cd spacecloud/infra && go test -mod=readonly ./... && ../../infra/node_modules/.bin/cdk synth SpaceCloudStack --no-lookups --quiet)
```

The API stack still needs the five Rust executables. Use the Rust toolchain, ARM64 target, Cargo Lambda and Zig versions in [Backend CI](.github/workflows/backend-ci.yml).

```sh
bash scripts/build-rust-lambdas.sh
(cd infra && npm run build -- --noEmit && npm test -- --runInBand && npm run cdk -- synth SpaceRustStack --no-lookups --quiet)
```

The Go build emits Linux ARM64 `bootstrap` binaries in `spacecloud/out/collect_launches`, `functions/out/collectdeepspace` and `functions/out/readdeepspace`. Rust packages also land in `functions/out`. These directories are build outputs.

## GitHub Actions

[Backend CI](.github/workflows/backend-ci.yml) checks pull requests into `main` and pushes to `main`. Only successful main pushes produce release candidates. Each candidate contains both synthesized CDK assemblies with the tested binaries. GitHub keeps these artifacts for 14 days. CI has no AWS deployment credentials.

[Backend deploy](.github/workflows/backend-deploy.yml) is a separate manual workflow. It accepts one existing stack and the successful CI run ID for the current `main` commit. It checks the repository, event, branch, commit and attempt, downloads the corresponding assembly, and prepares a CloudFormation change set.

The [release script](scripts/deploy-checked-assembly.sh) blocks removals and replacements except for API Gateway deployment rotation. CloudFormation can also flag a resource for conditional replacement when a dependency changes. The script permits CDK analytics metadata updates and narrowly scoped ARN references in log retention and Lambda permissions when the referenced function or event rule updates in place. Other conditional replacements stop the release for investigation. The workflow executes the inspected change set by ARN and waits for the stack update.

### One-time production setup

Protect the GitHub `production` environment with deployment restricted to `main` and required reviewers. Configure these **environment variables** in GitHub.

| Name | Value |
|---|---|
| `AWS_ACCOUNT_ID` | Twelve-digit account that owns the two existing stacks |
| `AWS_REGION` | `us-east-1` for the current Space Cloud stack and API certificate |
| `AWS_DEPLOY_ROLE_ARN` | Release role that trusts this repository's protected environment via OIDC |
| `HORIZONS_CONTACT` | Public, maintained email or HTTPS contact URL for the JPL User-Agent. An empty value pauses collection on the next API stack release. |

Follow [GitHub's AWS OIDC guidance](https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/oidc-in-aws). Restrict the role trust to audience `sts.amazonaws.com` and the exact subject for this repository's `production` environment. Check whether the repository uses immutable IDs in its subject. No long-lived AWS keys are needed. Verify the [CDK bootstrap roles](https://docs.aws.amazon.com/cdk/v2/guide/bootstrapping-env.html) exist in the intended account and region. Limit the release role to the required CDK deployment and asset publishing roles and permission to describe the target stacks, list and inspect change sets and execute the approved change sets for those stacks.

Before the first release, check for legacy external triggers and follow the [cutover checklist](docs/plans/go-consolidation.md#before-the-first-release). The release script requires the existing bucket or API in the template and checks that stack termination protection matches AWS. If a protected stack differs, preserve its protection in CDK before retrying.

For an authorized release, select **Backend deploy** on `main`, choose the stack and enter the run ID from the **Backend CI** summary. Dispatch each stack separately. If the commit changed or the artifact expired, obtain a successful build of the current commit first.

## Explorer operations

The collector requests Voyager 1, Voyager 2 and New Horizons in sequence at 00:15 UTC for that day's midnight epoch. Only the verified JPL Horizons API v1.2 format is accepted. The collector publishes `deep-space.json` with conditional writes and keeps previously valid values if an individual request fails. A partial refresh reports a Lambda error after saving the successful estimates. Check the collector error and missed-invocation alarms, configure notifications in the operating environment, and inspect logs before retrying. For a malformed stored object, restore the last validated snapshot before resuming.

The reader returns 503 and a retry interval before the first valid snapshot or if storage fails. A 200 response may contain older timestamps or a null estimate. Follow the [API contract and freshness rules](docs/plans/deep-space-explorer.md#when-data-is-missing) when consuming the data.
