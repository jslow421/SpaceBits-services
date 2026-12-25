# ISS tracker

`GET https://api.spacebits.net/iss` provides one public trajectory for plotting the International Space Station and finding local sighting opportunities. The browser computes both features from the same snapshot. Keep the observer's coordinates and calculations in the browser. The route takes no location parameters.

## Source and collection

The hourly Go collector downloads the public NASA Johnson Space Center text Orbit Ephemeris Message (OEM) and conditionally publishes `iss.json` in S3. NASA usually updates its forecast about three times a week. Its vectors cover about 15 days, typically at four-minute intervals, with two-second samples during reboosts. NASA supplies an estimated trajectory, and drag, planned maneuvers, and changes to those plans affect its accuracy. Show the trajectory issue time and attribute estimates to NASA. [NASA Spot the Station](https://www.nasa.gov/spot-the-station/) · [NASA trajectory file](https://nasa-public-data.s3.amazonaws.com/iss-coords/current/ISS_OEM/ISS.OEM_J2K_EPH.txt)

The collector accepts NASA's CCSDS OEM 2.0 text source with ISS identity, Earth center, EME2000 frame, and UTC epochs. It checks sample order, spacing, plausible positions and velocities, and declared validity. It keeps all source samples and segment boundaries. The reader serves the stored snapshot and applies the same data validation. [CCSDS Orbit Data Messages](https://www.nasa.gov/wp-content/uploads/2017/12/orbit_data_messages.pdf)

New publications require continuous coverage from the collection time through the next 72 hours. A failed fetch, invalid trajectory, or failed conditional S3 write retains the existing object. A repeated source generation time leaves the original `fetchedAtUtc` intact. An older generation raises a collector error. If a stored object becomes invalid, restore a validated snapshot or remove the bad object through normal operations before retrying collection.

## API contract

Example from the December 18, 2026 trajectory with the vector list shortened and an illustrative fetch timestamp. The actual response spans all reported sample times. All timestamp strings use RFC 3339 UTC. `sourceGeneratedAtUtc` is NASA's issue time. `fetchedAtUtc` is when the collector retrieved that generation for publication.

```json
{
  "schemaVersion": 1,
  "source": {
    "name": "NASA/JSC/FOD/TOPO",
    "url": "https://nasa-public-data.s3.amazonaws.com/iss-coords/current/ISS_OEM/ISS.OEM_J2K_EPH.txt"
  },
  "objectId": "1998-067A",
  "center": "EARTH",
  "referenceFrame": "EME2000",
  "timeSystem": "UTC",
  "positionUnit": "km",
  "velocityUnit": "km/s",
  "sourceGeneratedAtUtc": "2026-12-18T16:54:39.482Z",
  "fetchedAtUtc": "2026-12-24T23:00:00Z",
  "validFromUtc": "2026-12-18T12:00:00Z",
  "validUntilUtc": "2027-01-02T12:00:00Z",
  "segments": [
    {
      "epochUtc": "2026-12-18T12:00:00Z",
      "validFromUtc": "2026-12-18T12:00:00Z",
      "validUntilUtc": "2027-01-02T12:00:00Z",
      "vectors": [
        [0, -3372.124335626890, -2832.948711203170, 5160.696125018990, 3.35779385138080, -6.72872494428021, -1.50064877739446],
        [240, -2453.164376802310, -4324.925858784440, 4616.316258486860, 4.25344379570280, -5.62818993958473, -3.00819073579064]
      ]
    }
  ]
}
```

- Each vector is `[offsetSeconds, x, y, z, vx, vy, vz]`. Offsets can be fractional and increase from zero within each segment. Add the offset to that segment's `epochUtc`.
- The snapshot bounds describe the complete time envelope. Use the individual segment's inclusive `validFromUtc` and `validUntilUtc` to find usable data inside the envelope. The usable interval can be smaller than the sampled interval. If two segments share a valid endpoint, use the later segment there.
- A `200` response means the current time has coverage. Use `sourceGeneratedAtUtc` to show an older-forecast indicator after four days. Continue to display estimates within their valid windows and show how far ahead the forecast extends. An hourly collector run does not imply a new NASA trajectory.
- A missing, unreadable, invalid, or expired snapshot returns `503`, `Retry-After: 60`, and `Cache-Control: no-store`. A cached copy is usable only while it covers the requested time. During a gap or after expiry, show an unavailable state and offer a retry.

## Web handoff

1. Find the segment covering the requested UTC instant, then bracket that time with adjacent samples. At an exact sample use its position. Otherwise interpolate the position with cubic Hermite using the two endpoint positions and their velocities. For `u = (t - t0) / (t1 - t0)` and `dt = t1 - t0` in seconds, compute `(2u³ - 3u² + 1)p0 + (u³ - 2u² + u)dt v0 + (-2u³ + 3u²)p1 + (u³ - u²)dt v1`. Look up neighbors by epoch, since the spacing can vary. Stop at a segment boundary, gap, or validity limit and never extrapolate.
2. Transform from mean equator and equinox of J2000 (`EME2000`) to Earth-fixed coordinates at the interpolation instant, then convert to WGS84 longitude, latitude, and height. Use a frame-aware astronomy library and verify its inertial-frame convention. The Earth orientation transformation combines precession and nutation, Earth rotation, and polar motion. [IERS terrestrial and celestial frame conventions](https://iers-conventions.obspm.fr/content/chapter5/icc5.pdf)
3. For local sightings, compute topocentric azimuth and elevation from the observer's WGS84 location. Search the usable time ranges with finer steps than the source sampling and refine rise, peak elevation, and set. A visible opportunity needs sufficient elevation, a dark enough sky at the observer, and sunlight on the ISS. Use a solar-position and Earth-shadow model in a consistent frame. Weather, local obstructions, station attitude and orbit changes affect what a visitor can see. Present these as estimated sighting opportunities, and link to NASA for its predictions. [NASA sighting guidance](https://www.nasa.gov/spot-the-station/#how-do-i-spot-the-international-space-station)

## Verification

The December 18, 2026 NASA file downloaded on December 24 contained 5,403 vectors through January 2, 2027 at 12:00 UTC. Its 717,431-byte text response yielded a 613,453-byte snapshot and passed collection and reader validation at December 24, 2026 23:00 UTC. The file had 60-, 180-, and 240-second intervals. The archived excerpt in the automated tests was shortened from a NASA response recorded in April 2022. Synthetic tests exercise two-second cadence at a segment boundary, stale-but-covered data, insufficient coverage, malformed or unavailable source data, and publication conflicts. [Archived NASA OEM copy](https://gist.github.com/djflux/5061eae243d62c9fadefe610db729ad8)

After an authorized release, check an hourly collector invocation and its `iss.json` output, then check `GET /iss` and CORS from the website. Before enabling the web feature, compare plotted positions and selected pass times against an independent reference with an agreed tolerance. Exercise missing, expired, and older trajectories with a fixed clock.
