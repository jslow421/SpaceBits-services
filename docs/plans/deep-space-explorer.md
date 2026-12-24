# Deep Space Explorer

**How long did a signal arriving on Earth take to get here?** Lead with that question. A visitor should be able to compare three distant spacecraft at a glance, then learn what each one has done and how its distance was estimated.

## Web handoff

The backend supplies the feed. The following presentation and feature flag work belongs to the separate web project.

Keep the homepage launch countdown. Add a small Voyager 1 card that opens `/deep-space`, also reachable through a **Deep Space** navigation link. A sample card for December 24, 2026 could read *A signal from Voyager 1 takes about 24 hours and 3 minutes to reach Earth.*

On the dedicated page, show all three spacecraft on one horizontal distance scale starting at Earth. Label the bars directly, explain that 1 AU is about the average Earth–Sun distance, and include a text equivalent. This illustrates distance only. A map would need direction as well.

| Spacecraft | Distance from Earth | Signal to Earth | Speed relative to the Sun |
|---|---:|---:|---:|
| Voyager 1 | 173.50 AU | 24 h 03 min | 16.92 km/s |
| Voyager 2 | 145.54 AU | 20 h 10 min | 15.26 km/s |
| New Horizons | 67.31 AU | 9 h 20 min | 13.57 km/s |

These examples use **NASA/JPL Horizons trajectory estimates for 2026-12-24 at 00:00 UTC**. Always show the estimate time and source. Explain that Horizons models the trip a radio signal would make, without indicating whether the spacecraft was transmitting. Include miles or kilometers alongside AU in each mission's details.

Give each mission two or three dated milestones and a link to NASA. Cover the [Voyagers' crossings into interstellar space](https://science.nasa.gov/mission/voyager/interstellar-mission/) and [New Horizons' flybys of Pluto and Arrokoth](https://science.nasa.gov/mission/new-horizons/). Keep this editorial content with the website so visitors can still read it during a feed outage.

## Feed and interface

Reuse the [scheduled collection and API pattern](../../infra/lib/infra-stack.ts). The [Go build](go-consolidation.md) lets the feed ship independently of the five Rust ports. The defaults are a daily refresh shortly after 00:00 UTC, the dedicated key `deep-space.json`, and a public, throttled `GET /deep-space` with web CORS on the existing API.

1. EventBridge invokes one Go collector. Fetch each spacecraft sequentially for the same UTC midnight. Prevent overlapping runs, bound timeouts and retries, and back off on failures. Follow [JPL's fair use policy](https://ssd-api.jpl.nasa.gov/doc/index.php) with a product, version and maintained contact in the User-Agent. Provide that contact before enabling the schedule.
2. Request [Horizons](https://ssd-api.jpl.nasa.gov/doc/horizons.html) at `https://ssd.jpl.nasa.gov/api/horizons.api` with the target ID as `COMMAND`, `format=json`, `EPHEM_TYPE=OBSERVER`, `CENTER=500@399`, `QUANTITIES=20,21,22`, `CSV_FORMAT=YES` and `RANGE_UNITS=AU`. Use an explicit UTC date range and select the requested row. Parse the CSV table inside the JSON result between `$$SOE` and `$$EOE`. Check for errors even on HTTP 200.
3. Verify the target, Earth center, epoch, headers, signature and finite positive values. Read `delta` in AU, multiply `1-way_down_LT` in minutes by 60, and use `VmagSn` for Sun-relative speed. The other speed columns have [different meanings](https://ssd.jpl.nasa.gov/horizons/manual.html). The tested responses reported API 1.2 and the documentation lists 1.3. Accept versions covered by fixtures and alert on an unknown format.
4. Merge valid results with the last good estimates and publish one snapshot. A separate Go reader serves that snapshot without calling NASA. Restrict S3 access to this key, with writes only for the collector. The browser calls SpaceBits. Reuse the local Next.js feature flags, configuration, navigation and feed loading/retry patterns. The web project owns changes to `src/components/useSpaceFeed.ts`.

Response shape, shortened to one of three entries. Timestamps use RFC 3339. The sample fetch time is illustrative.

```json
{
  "schemaVersion": 1,
  "source": { "name": "NASA/JPL Horizons", "url": "https://ssd.jpl.nasa.gov/horizons/" },
  "spacecraft": [
    {
      "id": "voyager-1",
      "horizonsId": -31,
      "estimate": {
        "asOfUtc": "2026-12-24T00:00:00Z",
        "fetchedAtUtc": "2026-12-24T00:15:00Z",
        "distanceAu": 173.504137967130,
        "oneWayLightTimeSeconds": 86579.394861,
        "sunRelativeSpeedKmS": 16.9175251,
        "trajectoryRevisedOn": null
      }
    }
  ]
}
```

## When data is missing

- Include all three IDs. If one target fails, retain its prior estimate with its original dates or use `estimate: null` if none exists. Show earlier epochs separately from the newest comparison, even if less than a day apart. If every fetch fails, leave the stored object untouched and report the failure.
- In the web client, measure freshness from `asOfUtc`. After 36 hours mark the estimate stale and remove it from the comparison. After seven days hide its numbers. A trajectory revision date, if available, describes the model and does not determine freshness.
- Return 200 for a readable partial snapshot. If no usable snapshot has ever been published or storage is unavailable, return 503 and offer a retry. Keep existing homepage feeds usable. Alert on persistent failures or expired data.

## Verification and release

Use these values from sequential Horizons requests for 2026-12-24 00:00 UTC as test references. Round only for display.

| Slug | ID | `delta` (AU) | `1-way_down_LT` (minutes) | `VmagSn` (km/s) |
|---|---:|---:|---:|---:|
| `voyager-1` | -31 | 173.504137967130 | 1442.98991435 | 16.9175251 |
| `voyager-2` | -32 | 145.537278543076 | 1210.39663699 | 15.2626499 |
| `new-horizons` | -98 | 67.3078941998908 | 559.78268659 | 13.5710035 |

1. Test the parser and conversions with saved responses. Simulate a wrong target, wrong center, missing row, unsupported version, invalid number, timeout and failed write. Verify that no failure overwrites good data with bad values.
2. Test partial, stale, expired and unavailable states with a fixed clock. Confirm keyboard and mobile access, readable labels without hover, and a working retry. Keep navigation and the homepage card behind the same flag.
3. In an authorized staging release, check the full scheduled write, API read and static website flow. Verify the existing feeds still work. Enable the feature only after a good snapshot is available. Disable the flag to withdraw it.

**Later releases** could add a time slider and orbital paths using position vectors in one reference frame at matching times. Actual transmission status needs a separately verified source.
