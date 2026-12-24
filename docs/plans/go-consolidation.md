# SpaceBits migration to Go

## Scope and current state

The backend sources now live together in `SpaceBits-services`. The active launch collector and bucket stack came from [Space Cloud at 86737c3](https://github.com/jslow421/spacecloud/tree/86737c32b97b97f08592c044b419d3633cd5a9a4). Its unreferenced Go people handlers and old workflow are excluded. The new [Deep Space Explorer](deep-space-explorer.md) uses the application module in `functions/`. Five Rust functions remain. This is a source inventory, not a record of a production cutover.

Keep **two CloudFormation stacks**. [SpaceCloudStack](../../spacecloud/infra/infra.go) owns `spaceclouddatabucket` and the launch writer. [SpaceRustStack](../../infra/lib/infra-stack.ts) imports that bucket and owns the API and other handlers. Keep the stack names, construct IDs, physical names, domain and stages stable even as the runtime changes. Moving resources between stacks or translating the TypeScript CDK app is outside this migration.

| Feed | Production key | Refresh in UTC | GET contract at api.spacebits.net |
|---|---|---|---|
| Launches | `launches.json` | 00:00 and 12:00 | `/upcomingLaunches` → `launches.result`, `date` |
| Near-Earth objects | `near_earth_objects.json` | 05:00 daily | `/neo` requires API key → `data.near_earth_objects`, `updated_date_time` |
| People in space | `people_in_space.json` | Every two hours | `/people` → `people`, `update_time` |
| Explorer | `deep-space.json` | 00:15 daily when configured | `/deep-space` → `schemaVersion`, `source`, `spacecraft` |

## AWS baseline from December 24, 2026

Both stacks were in `UPDATE_COMPLETE` in `us-east-1` with termination protection off. All three existing schedules were enabled and their S3 objects had refreshed that day. The people collector is named `get-and-store-people-in-space` without a stack prefix. Preserve that name to avoid replacing the Lambda.

The deployed bucket still has deletion and replacement policies set to `Delete` and no versioning. The proposed retention policies protect the bucket during stack changes, but cannot recover an overwritten snapshot. Save a separate copy of each object before switching writers.

The AWS account has a GitHub OIDC provider and CDK bootstrap version 25. The backend repository had no GitHub environments or Actions variables at inspection time. Configure a dedicated production role and environment before releasing. The only SpaceBits CodeBuild project found in this region was for the web application, which has its own release process.

## Before the first release

1. Compare deployed templates, schedules, API settings, IAM and release triggers against the assemblies from [GitHub Actions](../../README.md). Check any externally managed CodeBuild projects and the previous repository's release process for duplicate publishers. Disable obsolete triggers only as part of an authorized cutover. Verify one release path per stack and one writer per key.
2. Capture sanitized S3 and API examples for each existing feed and save recoverable snapshots and the working deployment packages and settings. Check both web and mobile consumption, including the mobile [people](https://github.com/jslow421/spacebits-mobile/blob/a4015dd7b88b66922e97dc232e5a84c7d8db0553/components/people-in-space.jsx) and [NEO](https://github.com/jslow421/spacebits-mobile/blob/a4015dd7b88b66922e97dc232e5a84c7d8db0553/components/neo.jsx) readers. Verify deployed consumers independently of local worktrees.
3. Review the `SpaceCloudStack` change set first. The original bucket declared `DESTROY`. Require retention for deletion and replacement, the same bucket logical ID and name, and no bucket replacement. Validate the launch writer with the current Rust reader. Observe two scheduled writes before retiring the former release path. Never destroy the stack to move its source.
4. Review `SpaceRustStack` separately. Confirm no unexpected IAM expansion, route, schedule or domain changes. Check the Explorer IAM roles, contact parameter and schedule. Verify the new snapshot before the separate web team enables the feature. No frontend rollout is part of this repository.

## Remaining ports in order

Use one focused change per row. Start with saved payloads, compare old and new results from identical input, then switch the existing function in place. Keep the old package available. Build each Go command as a Linux ARM64 bootstrap on `provided.al2023` with the existing make and Actions targets. Preserve the asset path until both build and CDK are switched together. Give each function only its own S3 actions and required parameters. The legacy shared Rust role currently has bucket-wide read, write and delete permissions, including on the Explorer key. Replace it with key-specific roles as the handlers move over. After the last port, verify that no legacy grants remain.

| Order | Rust source | Behavior and migration checks |
|---|---|---|
| 1 | [Launch reader](../../functions/readupcominglaunches/src/main.rs) | Use the Go collector's snapshot. Preserve nullable fields, `statename` input and `state_name` output, weather number types, the existing date placeholder, empty lists and the launch envelope. Validate both timed and unscheduled launches. |
| 2 | [NEO reader](../../functions/retrievenearearthobjects/src/main.rs) | Move the hardcoded key into configuration. Compare both timestamp fields, nested arrays, links and units. Test API Gateway rejection without a key, success with a valid key and browser preflight. |
| 3 | [People reader](../../functions/readpeople/src/main.rs) | Keep the timestamp format and known craft labels, including `Shenzhou 15` mapping to `Shenzhou15`. Define a string fallback for new craft names and test it. Leave web visibility to the web owner. |
| 4 | [NEO collector](../../functions/collectandstorenearearthobjects/src/main.rs) | Preserve the SSM key location and the `out/readnearearthobjects` asset. Select the requested UTC day explicitly. Check midnight rollover, empty results, HTTPS JPL links and all distance/velocity units. Sanitize URLs so a NASA key cannot leak into logs or public links. Propagate failed writes. |
| 5 | [People collector](../../functions/getpeopleinspacedata/src/main.rs) | Select and test an HTTPS source before switching away from plaintext Open Notify. Verify attribution, crew coverage, craft names and timestamp compatibility. If the source remains unresolved, keep this port separate so the others can ship. |

The five existing handlers use `provided.al2`. [AWS's runtime schedule](https://docs.aws.amazon.com/lambda/latest/dg/runtime-support-policy.html) lists July 29, 2027 for blocking new functions and August 31, 2027 for blocking updates on that runtime. Recheck dates before release. If a port is delayed, verify its existing Rust binary on AL2023 and move its runtime separately before the deadline. Test rollback on a supported runtime.

## Acceptance and recovery

- **Readers** — Compare status, CORS and JSON against fixtures, including missing and malformed snapshots. Verify client rendering and authentication. Restore the previous package and settings on any regression.
- **Collectors** — Test timeouts, upstream schema changes and failed writes. Compare trial outputs under isolated keys. Never let two writers target the same production key. On failure pause the affected writer, reinstate its package and settings, restore the saved object if needed, and check the reader before resuming.
- **Each release** — Require independent review, a change set with no unexpected replacement or deletion, endpoint smoke checks, and two successful scheduled cycles with fresh data. Record results with the release.
- **Retirement** — After the final successful port, remove unused Rust crates, shared models, lockfiles and the Rust build steps together. Confirm both stacks build from a clean checkout. Archive the former repository only after explicit approval and a check for remaining consumers.
