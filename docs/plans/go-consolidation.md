# SpaceBits Go migration and recovery

All eight application functions build from [one Go module](../../functions/go.mod). The [launch collector](../../functions/collectNextRocketLaunches) and [bucket stack](../../spacecloud/infra/infra.go) came from [Space Cloud at 86737c3](https://github.com/jslow421/spacecloud/tree/86737c32b97b97f08592c044b419d3633cd5a9a4). The [Explorer](deep-space-explorer.md) collector and reader also ran in Go before this migration. The five remaining ports ship together in the API assembly. A successful push build on `main` starts the production release.

Keep the two CloudFormation stacks. **SpaceCloudStack** owns `spaceclouddatabucket` and the launch writer. **SpaceRustStack** imports the bucket and owns the API and other handlers. Some resource names still contain "Rust" to preserve their identities. Keep the same names, asset paths, domain and stage during the update.

| Feed | Production key | Refresh in UTC | GET contract at api.spacebits.net |
|---|---|---|---|
| Launches | `launches.json` | Every 15 minutes | `/upcomingLaunches` → `launches.result`, `date` |
| Near-Earth objects | `near_earth_objects.json` | 05:00 daily | `/neo` requires an API key → `data.near_earth_objects`, `updated_date_time` |
| People in space | `people_in_space.json` | Every two hours | `/people` → `people`, `update_time` |
| Explorer | `deep-space.json` | 00:15 daily when configured | `/deep-space` → `schemaVersion`, `source`, `spacecraft` |

## What changes

- The [launch reader](../../functions/readupcominglaunches) keeps the previous envelope, placeholder date, nullable fields, integer weather values and `statename` to `state_name` conversion.
- The [NEO reader](../../functions/retrievenearearthobjects) and [collector](../../functions/collectandstorenearearthobjects) share [snapshot validation](../../functions/internal/neo). The collector selects the requested UTC day and reads the encrypted NASA key from `/space_cloud/keys/nasa_api_key`. Both paths strip API keys from upstream links, including links in older snapshots.
- The [people collector](../../functions/getpeopleinspacedata) replaces the plaintext Open Notify feed with [Launch Library 2 by The Space Devs](https://thespacedevs.com/llapi). It joins active human space travelers to station expeditions by astronaut ID. People without a station match appear as `Unknown`. Incomplete responses or missing ISS or Tiangong coverage leave the last snapshot untouched. Revisit that coverage check if either station becomes uncrewed. The [reader](../../functions/readpeople) retains the timestamp, maps `Shenzhou 15` to `Shenzhou15` and accepts other craft names as strings.
- The launch, NEO and people collectors and readers share a 2 MiB snapshot limit. Collectors check the encoded size before replacing data. The [readers](../../functions/internal/feedreader) return 503 with a retry interval for unavailable or invalid snapshots. API Gateway continues to enforce the NEO client key separately from the NASA credential.
- The five ports use Linux ARM64 bootstraps on `provided.al2023`. Each has one object permission and its own logging permissions. Four functions move to separate roles before the original role narrows to the NEO collector. Only this collector needs SSM access.

## Cutover

1. Run the [local checks and Backend CI](../../README.md#local-checks). Retain the previous release assembly and verify that the Lambda packages and configuration can be restored. Privately back up each current S3 object before changing writers. Bucket retention alone does not recover overwritten data. Treat old NEO backups as sensitive.
2. Test both new collectors against isolated storage and compare reader responses using the same inputs. Check the live Launch Library roster, station labels and timestamp with the mobile and web consumers. Keep one production writer per key.
3. A successful push build on `main` triggers [Backend deploy](../../.github/workflows/backend-deploy.yml). Complete the preflight checks and approve the pending production job outside the collection windows. One approval covers **SpaceCloudStack** and **SpaceRustStack**, in that order. The second update requires the first to succeed. Verify bucket retention and the launch feed. Keep the deployment guard enabled. Expect four new roles and policies, five in-place function migrations and a narrower existing role and policy. Investigate unexpected replacements, removals, grants or routing changes before retrying.
4. Monitor requests during the update because Lambda applies configuration and code separately. Check CORS and response bodies for all four routes. Verify 403 on unauthenticated `/neo`, success with a valid client key and no NASA key in any response link. After the reader and writer are safe, rotate the upstream NASA credential through the existing secure parameter and verify the refreshed snapshot without printing the key.
5. Verify fresh timestamps, counts and usable responses after two scheduled cycles per writer. Watch function errors and the age of stored objects. Keep release evidence separate from source tests.

## Recovery

If a collector fails, pause its schedule before restoring a known good snapshot or package. Restore matching configuration and permissions with the package, verify the reader, then resume one writer. Avoid restoring a reader that publishes credentials or a writer that reintroduces them. Use sanitized NEO data and keep the safe reader in place during recovery. Check the previous people reader accepts every stored craft label before rolling it back. Use an explicitly authorized recovery release for infrastructure changes. Keep the bucket, API and both stacks in place.
