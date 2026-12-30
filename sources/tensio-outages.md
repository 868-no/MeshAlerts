# Tensio (power outages)

Ongoing and planned power cuts from Tensio, the grid operator in Trøndelag. This is the backend of the map at `https://www.tensio.no/no/kunde/strombruddskart`.

- **Auth:** none
- **Licence:** not stated
- **Format:** JSON (summary API), GeoJSON (map layers)
- **Status:** verified 2026-12-30; undocumented, found in the site's JavaScript

Tensio has two grid areas, `TS` (south) and `TN` (north). Each needs its own query.

## Summary API

```
GET https://api-www.tensio.no/power-outage/features?status={status}&region={region}&includeArcgisFeatures=false&cached=true
```

- `status`: `Ongoing`, `Planned`, `Terminated`
- `typeTxt` values seen: `Utkobling` (planned cut) and `Driftsforstyrrelse` (fault)
- `region`: `TS`, `TN`
- Returns a JSON array; `[]` when there is nothing.

```json
{
  "region": "TS",
  "id": "84042303",
  "status": "Terminated",
  "typeTxt": "Utkobling",
  "customerWebText": "Tensio har planlagt en strømutkobling i dette området",
  "municipalTxt": "Rennebu",
  "reasonTxt": "Lav spenning ",
  "progress": null,
  "numAbRegained": 0,
  "numAb": 12,
  "startTime": 1797922800000,
  "lastUpdated": 1797923647000,
  "timeLimit": 1797930000000,
  "isPoint": true,
  "terminatedTimestamp": 1797924300000
}
```

- `numAb` is customers affected, `numAbRegained` customers restored.
- `timeLimit` is the expected restore time.
- Timestamps are epoch milliseconds.

## Map layers (ArcGIS)

```
GET https://kart.tensio.no/enterprise/rest/services/Hosted/{service}/FeatureServer/{layer}/query?where=1%3D1&outFields=*&outSR=4326&f=geojson
```

- `service`: `StromstansTS`, `StromstansTN`
- Layers:

| Layer | Name | Content |
|---|---|---|
| 0 | `stromstans_point` | Current outages, points |
| 1 | `stromstans_polygon` | Current outages, areas |
| 2 | `stromstans_fremtidig_point` | Planned outages, points |
| 3 | `stromstans_fremtidig_polygon` | Planned outages, areas |

- Fields: `eventid`, `customer_web_text`, `municipal_txt`, `num_ab`, `num_ab_regained`, `starttime`, `timelimit`, `type_txt`, `gridlevel_txt`, `reason_txt`, `progress`, `last_updated`.
- `returnCountOnly=true&f=json` gives a cheap count.
- `StromstansHistoricalTS` and `StromstansHistoricalTN` hold history.
- The server also has `StromstansTest*` and `StromstansDev*` services; do not use them.

Only needed if geometry is wanted. The summary API is enough for text alerts.

## Caveats

- Undocumented and can change without notice.
- At the time of testing the ArcGIS planned layers for TS had 2 points and 1 polygon while the summary API returned no `Planned` items for TS, so the two do not always agree. Worth comparing over time.
- No stated terms; consider asking Tensio before republishing.

## Notes for summarising

- Rank by `numAb`; small cuts of a few customers are not worth airtime.
- Report municipality, customers affected and expected restore time.

## In MeshAlerts

- **Source name:** `tensio` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/tensio.go`
- **Polling:** every 3 minutes; unconditional (two requests, one per grid area)
- **Endpoint used:** the summary API with `status=Ongoing` for `TS` and `TN`. Planned outages and the map layers are not used.
- **Severity by customers affected:** under 20 `info` (not published), 20+ `minor`, 200+ `moderate`, 1000+ `severe` (sent at once).
- **Resolved:** an outage that disappears from the ongoing list is reported as over, if it was announced.
- **Not yet observed:** no outage was ongoing during development, so the code has only seen ended ones (same format) and edited test data.
