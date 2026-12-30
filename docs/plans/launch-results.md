# Launch results

`GET https://api.spacebits.net/launch-results` lists up to 20 recent launches and how they went, newest first. It is public, requires no API key and takes no parameters. The mobile app is built against this contract.

## Source and collection

An hourly Go collector makes one request per attempt to [Launch Library 2 by The Space Devs](https://thespacedevs.com/llapi) and publishes `launch-results.json` in S3:

```
https://ll.thespacedevs.com/2.3.0/launches/previous/?format=json&limit=20&mode=normal
```

Keyless access is limited to 15 requests per hour per IP address. The people and [upcoming launches](upcoming-launches.md) collectors draw on the same allowance.

## API contract

Illustrative example. All timestamps are RFC 3339 UTC.

```json
{
  "updated_at": "2026-12-25T01:05:22Z",
  "launches": [
    {
      "id": "00000000-0000-4000-8000-000000000001",
      "name": "Falcon 9 Block 5 | Starlink Group 10-30",
      "mission": "Starlink Group 10-30",
      "launched_at": "2026-12-24T11:30:00Z",
      "outcome": "success",
      "provider": "SpaceX",
      "vehicle": "Falcon 9 Block 5",
      "pad": "Space Launch Complex 40",
      "location": "Cape Canaveral SFS, FL, USA",
      "orbit": "Low Earth Orbit",
      "mission_description": "A batch of satellites for the Starlink constellation.",
      "failure_reason": null
    }
  ]
}
```

Every key is always present. `id`, `name`, `launched_at` and `outcome` are never null. `mission`, `provider`, `vehicle`, `pad`, `location`, `orbit`, `mission_description` and `failure_reason` are strings or null. Blank upstream values become null.

`launched_at` is the launch time (`net`) reported by Launch Library. `vehicle` is the full configuration name when available. `failure_reason` can be null for a failed launch.

| `outcome` | Launch Library status ID |
|---|---|
| `success` | 3 (success), 9 (payload deployed) |
| `failure` | 4 |
| `partial_failure` | 7 |
| `in_flight` | 6 |
| `unconfirmed` | Any other or no status |

An `unconfirmed` result must not be presented as a success or a failure.

## Freshness

`updated_at` is when the collector last published a successful response. It normally advances every hour. It does not say when Launch Library last edited a record. Outcomes, including `in_flight` and `unconfirmed`, can change in later snapshots. A launch can take more than an hour to appear.

The reader has no expiry. During an upstream outage it keeps serving the last good snapshot with its original `updated_at`, so clients should show that time and indicate when it is more than three hours old.

## When data is missing

A missing, unreadable or invalid snapshot returns `503` with `Retry-After: 60`, `Cache-Control: no-store` and `{"error":"Feed is temporarily unavailable."}`. This is the expected response between deployment and the first successful collection.

## Failures and operations

An HTTP error, redirect, timeout, oversized or malformed response, or a response with no usable launch fails the run and leaves the previous snapshot in place. A record without an `id`, `name` or valid `net` is logged and skipped. Missing or unexpectedly typed optional values become null, and an unrecognized status becomes `unconfirmed`.

The collector runs at 15 minutes past each hour. Lambda retries a failed run after one minute and again after two more. The stack alarms when two hourly runs in a row fail all three attempts, and on missed hourly invocations. A run that succeeds on retry does not count. The failure alarm evaluates whole clock hours, so it fires after the hour of the second failed run ends. Configure notifications in the operating environment. After an authorized release, check a collector invocation, its `launch-results.json` output and `GET /launch-results`.

## Verification

Offline tests use a hand-written [response fixture](../../functions/collectlaunchresults/testdata/launches.json) in the Launch Library 2.3.0 shape. The fixture is not a recorded response. Compare a live response with the fixture and the published feed at the first release.
