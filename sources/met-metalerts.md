# MET MetAlerts (weather warnings)

Official weather warnings from the Norwegian Meteorological Institute: wind, rain, snow, ice, forest-fire danger, storm surge and more.

- **URL:** `https://api.met.no/weatherapi/metalerts/2.0/current.json?county=50`
- **Docs:** `https://api.met.no/weatherapi/metalerts/2.0/documentation`
- **Auth:** none
- **Licence:** NLOD 2.0 / CC BY 4.0 (credit MET Norway)
- **Format:** GeoJSON FeatureCollection built from CAP; `.xml` gives an RSS of CAP files
- **Status:** verified 2026-12-30 (no active warnings for Trøndelag at the time; fields confirmed from warnings elsewhere in the country)

## Response

```json
{"features": [], "lang": "no", "lastChange": "2026-12-30T17:17:11+00:00", "type": "FeatureCollection"}
```

That is the response for Trøndelag when nothing is in force. The fields below were seen in live warnings for other counties (the same request without `county`).

- `properties.event` (`snow`, `gale`, `icing`, …) and `eventAwarenessName` (`Snø`)
- `properties.riskMatrixColor` (`Yellow`, `Orange`, `Red`) and `awareness_level` (`2; yellow; Moderate`)
- `properties.area` (free text, e.g. "deler av Akershus, Oslo, …"), `county` and `municipality` (lists of numbers)
- `properties.geographicDomain` (`land` or `marine`); marine warnings have an empty `county`
- `properties.title`, `description`, `instruction`, `consequences`
- `properties.type` (`Alert` or `Update`) and `status` (`Actual`)
- `properties.id` — **changes every time a warning is updated**, so it cannot be used to follow a warning over time
- `when.interval` (start and end)
- `geometry` (affected polygon)

```json
{
  "area": "deler av Akershus, Oslo, Buskerud, Vestfold, Telemark og Agder",
  "county": ["32", "33", "34", "3", "39", "40", "42"],
  "event": "snow",
  "eventAwarenessName": "Snø",
  "geographicDomain": "land",
  "id": "2.49.0.1.578.0.20261230095548.002",
  "riskMatrixColor": "Yellow",
  "status": "Actual",
  "type": "Update",
  "description": "Torsdag, nyttårsaften, ventes 10-20 cm snø, lokalt mer. ..."
}
```

## Requirements and caveats

- **User-Agent:** MET's terms require an identifying User-Agent with contact info; generic ones can be blocked.
- **Caching:** honour `Expires` and send `If-Modified-Since`. The API sends `Last-Modified` and answers 304 when nothing changed (verified).
- `county=50` filters to Trøndelag. Marine areas off the coast are not counties and need separate handling if wanted.

## Notes for summarising

- The colour level is the natural priority field.

## In MeshAlerts

- **Source name:** `metalerts` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/metalerts.go`
- **Polling:** every 5 minutes; conditional request
- **Identity:** because `id` changes on update, a warning is identified by `event`, `geographicDomain` and `area` together. If MET rewords the area, the warning is treated as a new one.
- **Severity:** yellow is `moderate` (digest), orange `severe` and red `extreme` (both sent at once).
- **Scope:** only warnings whose `county` list contains the configured county; marine warnings are therefore not included.
