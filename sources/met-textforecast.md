# MET Textforecast (written forecasts)

Forecaster-written text forecasts. Useful as a short daily summary rather than as alerts.

- **URL:** `https://api.met.no/weatherapi/textforecast/3.0/?forecast={product}`
- **Auth:** none
- **Licence:** NLOD 2.0 / CC BY 4.0 (credit MET Norway)
- **Format:** GeoJSON, one feature per forecast area
- **Status:** verified 2026-12-30 (`landoverview`, about 155 kB)

## Products

Allowed values for `forecast`, as returned by the API:

- `landoverview` — land areas
- `coast_no`, `coast_en` — coastal waters
- `sea_no`, `sea_en`, `sea_wmo` — open sea
- `severe-weather-outlook`

There is no `gale` product in this version.

## Requirements and caveats

- Same User-Agent and caching rules as [met-metalerts.md](met-metalerts.md).
- The response covers the whole country; pick the Trøndelag areas by name or geometry. The area names were not inspected yet.

## Related MET products

Listed on `https://api.met.no/weatherapi/` and not yet tested: `locationforecast/2.0`, `nowcast/2.0`, `oceanforecast/2.0`, `tidalwater/1.1`, `airqualityforecast/0.1`.

## Notes for summarising

- The text is long; it needs condensing to fit a Meshtastic message.
- Suggested polling: a few times a day.

## In MeshAlerts

Not implemented. This is a daily summary, not an event, and the publisher has no once-a-day slot yet.
