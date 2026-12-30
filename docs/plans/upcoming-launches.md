# Upcoming launches from Launch Library 2

`GET https://api.spacebits.net/upcoming-launches` returns up to 25 scheduled launches, soonest first. The public endpoint takes no parameters or API key. It runs alongside RocketLaunch.Live's `/upcomingLaunches`. Existing clients can continue using that route, its numeric IDs and its pad forecasts.

## API contract

This example shows one confirmed time. Timestamps use RFC 3339 UTC.

```json
{
  "updated_at": "2027-01-03T20:00:00Z",
  "launches": [
    {
      "id": "00000000-0000-4000-8000-000000000001",
      "name": "Falcon 9 Block 5 | USSF-494",
      "mission": "USSF-494",
      "provider": "SpaceX",
      "vehicle": "Falcon 9 Block 5",
      "pad": "Space Launch Complex 40",
      "location": "Cape Canaveral SFS, FL, USA",
      "orbit": null,
      "mission_description": null,
      "status": { "id": 1, "name": "Go for Launch", "abbrev": "Go" },
      "net_precision": { "id": 1, "name": "Minute", "abbrev": "MIN" },
      "net": "2027-01-04T00:11:00Z",
      "liftoff_at": "2027-01-04T00:11:00Z",
      "window_start": "2027-01-04T00:11:00Z",
      "window_end": "2027-01-04T04:11:00Z",
      "probability": null,
      "weather_concerns": null
    }
  ]
}
```

Each launch has a string UUID, a display name and a reference date (`net`). Other fields can be null. The UUID also identifies the launch in [launch results](launch-results.md). Keep the UUID intact in links, calendar UIDs and saved reminders. There is no mapping to RocketLaunch.Live IDs. Never match a saved reminder by title or date alone.

The [sample snapshot](../../functions/collectlaunchschedule/testdata/snapshot.json) includes a hold and a month-only estimate. `status` and `net_precision` each carry a numeric ID and string labels when present. Use the ID for logic and fall back to neutral text for unknown codes or empty labels.

- `net` means no earlier than. Use it for sorting and coarse dates only. For example, a month estimate can have a timestamp at midnight on the last day of the month. Show the month in UTC, without implying a day or time. If precision is unknown, show “Time TBD”.
- `liftoff_at` is the only countdown, calendar and reminder anchor. It requires a future time at collection, [Go status](https://ll.thespacedevs.com/2.3.0/config/launch_statuses/?format=api) (1) and [second or minute precision](https://ll.thespacedevs.com/2.3.0/config/net_precisions/?format=api) (0 or 1). A hold, tentative time or coarse estimate leaves it null. Recheck the clock and freshness before use. A missing launch or elapsed time does not prove a launch succeeded.
- `window_start` and `window_end` describe a window containing the scheduled liftoff. Both are null if the timing is uncertain or the bounds are missing or inconsistent. Equal bounds mean an instantaneous opportunity.
- `probability` is a percentage from 0 through 100. `weather_concerns` is provider text. Both are suppressed when `liftoff_at` is null to avoid showing information from a previous attempt. Neither supplies pad temperature, wind or a local forecast. Hide absent values and credit [The Space Devs](https://thespacedevs.com/llapi).

## Collection and freshness

Every 15 minutes the API stack collector requests [the upcoming schedule](https://ll.thespacedevs.com/2.3.0/launches/upcoming/?format=json&limit=25&mode=normal&hide_recent_previous=true) once. It excludes recent previous launches and writes only `upcoming-launches.json`. Four scheduled requests per hour share the [15 per IP hourly allowance](https://github.com/TheSpaceDevs/Tutorials/blob/main/faqs/faq_LL2.md) with launch results and people. Clients should always read the SpaceBits API.

`updated_at` records successful collection time. A failed refresh leaves the last good snapshot in place. A 200 response can therefore be old, and clients can cache it for five minutes. Show the collection time, mark snapshots over an hour old as stale and suppress time-sensitive actions until refreshed. A successful empty list is a valid schedule with no entries.

Before the first collection or when the snapshot cannot be read or validated, expect HTTP 503 with `Retry-After: 60`, `Cache-Control: no-store` and `{"error":"Feed is temporarily unavailable."}`. Wait at least a minute before retrying.

## Parallel rollout

After deployment, verify both routes independently. Check that `updated_at` advances, compare overlapping missions and time changes across refreshes, and inspect discrepancies against the launch operator's published schedule. Check for collection errors, missed invocations and upstream throttling. Confirm the original `launches.json` still refreshes independently. Keep existing clients on their current feed until each migration is ready. A client rollback can select the original endpoint with its original parser and cache.
