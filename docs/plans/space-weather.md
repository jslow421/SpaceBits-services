# Space Weather & Aurora

`GET https://api.spacebits.net/space-weather` serves the most recent available NOAA Space Weather Prediction Center products. A scheduled Go Lambda refreshes the `space-weather.json` S3 object every five minutes. The public reader serves the snapshot with CORS and requires no API key.

- **Aurora near now.** NOAA's OVATION grid covers both hemispheres at 1° resolution. Use the forecast timestamp for the map label. Its lead time is typically 30–90 minutes and can be zero when NOAA falls back to Kp input. [NOAA aurora product](https://www.swpc.noaa.gov/products/aurora-30-minute-forecast)
- **Geomagnetic activity and tonight's outlook.** NOAA's planetary Kp series includes recent observations and upcoming estimates and predictions in three-hour UTC periods. Kp is a dimensionless planetary index on a 0–9 scale. [NOAA planetary K-index](https://www.swpc.noaa.gov/products/planetary-k-index), [NOAA three-day forecast](https://www.swpc.noaa.gov/products/3-day-geomagnetic-forecast)

## Response contract

Each successful response has `schemaVersion: 1` and includes both keys, `aurora` and `geomagnetic`. A missing or expired product is returned as `null`. Timestamps are RFC 3339 UTC. `fetchedAtUtc` records when SpaceBits retrieved the product. `expiresAtUtc` gives the exclusive SpaceBits serving cutoff and is derived from NOAA's timestamps.

Excerpt from the December 25, 2026 fixture. The Base64 map is abbreviated and only four Kp rows are shown.

```json
{
  "schemaVersion": 1,
  "aurora": {
    "sourceUrl": "https://services.swpc.noaa.gov/json/ovation_aurora_latest.json",
    "observationTimeUtc": "2026-12-25T04:57:00Z",
    "forecastTimeUtc": "2026-12-25T05:40:00Z",
    "fetchedAtUtc": "2026-12-25T05:05:00Z",
    "expiresAtUtc": "2026-12-25T06:10:00Z",
    "grid": {
      "longitudeStartDeg": 0,
      "latitudeStartDeg": -90,
      "longitudeCount": 360,
      "latitudeCount": 181,
      "stepDeg": 1,
      "valueUnit": "NOAA SWPC OVATION percent",
      "valuesBase64": "..."
    }
  },
  "geomagnetic": {
    "sourceUrl": "https://services.swpc.noaa.gov/products/noaa-planetary-k-index-forecast.json",
    "fetchedAtUtc": "2026-12-25T05:05:00Z",
    "expiresAtUtc": "2026-12-25T07:00:00Z",
    "periodHours": 3,
    "series": [
      {"startsAtUtc": "2026-12-24T18:00:00Z", "kp": 5.67, "kind": "observed", "noaaScale": "G2"},
      {"startsAtUtc": "2026-12-25T00:00:00Z", "kp": 3.33, "kind": "observed", "noaaScale": null},
      {"startsAtUtc": "2026-12-25T03:00:00Z", "kp": 4.33, "kind": "estimated", "noaaScale": null},
      {"startsAtUtc": "2026-12-26T00:00:00Z", "kp": 2.67, "kind": "predicted", "noaaScale": null}
    ]
  }
}
```

### Aurora grid

`valuesBase64` is standard Base64. Decode it to 65,160 unsigned bytes, each in the range 0–100 and carrying NOAA's original gridded model value. Coordinates are geographic latitude and east longitude in degrees, with latitude −90 through +90 and longitude 0 through 359. Each row holds one latitude. Within a row, longitude increases eastward. Latitude increases between rows. Index zero is (longitude 0°, latitude −90°). Index 360 is (longitude 0°, latitude −89°).

```ts
const values = Uint8Array.from(atob(grid.valuesBase64), (character) => character.charCodeAt(0))
const index = (latitude - grid.latitudeStartDeg) / grid.stepDeg * grid.longitudeCount
  + (longitude - grid.longitudeStartDeg) / grid.stepDeg
```

Use the index formula on grid coordinates. To map a cell to a −180° to +180° longitude system, subtract 360 from longitudes at or above 180. Both poles and the equator are included. Zero is a valid model value. The complete grid is available as a unit and the raw tuples are checked for unique positions and valid values. NOAA describes OVATION's relationship between modeled aurora intensity and viewing probability. Local skies, daylight, terrain, light pollution and viewing direction all affect what a person can see. Use the grid for an auroral oval and model legend. SpaceBits supplies no location-specific visibility percentage. [NOAA OVATION model and viewing guidance](https://www.swpc.noaa.gov/products/aurora-30-minute-forecast)

### Kp series

Periods are ordered by `startsAtUtc` and cover three hours each, inclusive at the start and exclusive at the end. Keep the NOAA `kind` distinction when presenting the series. `observed` denotes an observation, `estimated` denotes a NOAA estimate and can include periods that have yet to start, and `predicted` denotes the subsequent forecast. Display `noaaScale` where NOAA supplied it. A null scale means NOAA supplied no scale value for that row. The series may have coverage gaps.

For a current conditions card, select the latest `observed` period and show its time. The active period may have an `estimated` row, which can be shown with its estimate label. Show the latest observation as delayed once six hours have elapsed since its period began without a newer observation. For tonight, convert the visitor's evening and following morning to UTC and show the overlapping `estimated` and `predicted` periods, preserving the labels. If NOAA's series covers only part of the local night, show the covered periods and mark the rest unavailable. Kp describes planetary geomagnetic activity. It cannot supply a local aurora probability or turn the near-term OVATION map into an all-night map.

## Validity and failures

- The reader serves the map until 30 minutes after NOAA's forecast target. If the target time has passed, label it as an earlier forecast and show the target time. The extra 30 minutes is a SpaceBits display window.
- The reader serves Kp until the earlier of the last outlook period's end and seven hours after the most recent observation period started. The seven-hour window allows one hour for NOAA to publish after the next period closes. The NOAA JSON identifies the periods and provides no separate outlook issuance timestamp. Repeated downloads cannot extend either cutoff with old source data.
- One available product is sufficient for HTTP 200. Before the first good snapshot, when both products expire, or when the snapshot is unreadable or invalid, the API returns HTTP 503 with `Retry-After: 60`. A client holding a response should apply `expiresAtUtc` to each product independently.
- The collector validates each upstream response independently. If one refresh fails, a successful product can be published beside the retained product with its original timestamps, or beside `null` before its first successful fetch. Total upstream failure leaves S3 untouched. The collector reports partial and total failures so Lambda error monitoring can detect them.
- Collection uses separate eight-second limits for each NOAA request and S3 operation, with a 40-second collection context. Source bodies and stored snapshots are size bounded. Conditional S3 writes guard against overlapping collections overwriting each other. If an existing snapshot cannot be parsed or validated, operators should investigate the object and restore a validated snapshot before collection resumes.

## Web handoff and verification

Integrate the route with the web project's existing feature flags, feed loading and retry behavior. Attribute both visualizations to NOAA SWPC. Provide a northern and southern map with shared scale, a text equivalent for the modeled activity and timestamps, and a local-time Kp outlook with legible observed, estimated and predicted labels. Render partial states independently so a missing map leaves the outlook usable. Keep existing homepage feeds available during a space-weather outage.

The full NOAA responses captured December 25, 2026 at about 05:05 UTC passed parsing and reader checks. Offline tests use the [OVATION excerpt](../../functions/internal/spaceweather/testdata/ovation-excerpt.json), completed with synthetic zero-value cells, and the full [Kp fixture](../../functions/internal/spaceweather/testdata/kp.json) in NOAA's current object-row format. Tests exercise grid validation and reordering by coordinate, Kp status and source freshness, partial refresh, storage failure and reader expiry. After an authorized release, verify the scheduled write with both products, the public read and the website presentation before enabling the web feature.
