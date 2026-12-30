# Entur SIRI-SX (public transport deviations)

Situation messages for buses, trams, boats and trains from the national public transport data hub.

- **URL:** `https://api.entur.io/realtime/v1/rest/sx?datasetId={operator}`
- **Docs:** `https://developer.entur.org`
- **Auth:** none
- **Licence:** NLOD
- **Format:** SIRI 2.0 XML
- **Status:** verified 2026-12-30

## Datasets for Trøndelag

| `datasetId` | Operator |
|---|---|
| `ATB` | AtB: buses, trams and boats in Trøndelag |
| `BNR` | Bane NOR: rail infrastructure, national |

Other operators relevant to the county (for example the train operator on Trønderbanen, and ferry operators) have their own IDs, which were not looked up yet.

## Parameters

- `datasetId` — operator
- `maxSize` — limit on returned situations
- `requestorId` — a stable ID of your choosing; from memory of the Entur docs, later calls with the same ID return only changes. Not tested.

## Response

Each situation is a `PtSituationElement`. Elements seen:

- `CreationTime`, `ParticipantRef`, `SituationNumber` (stable identifier), `Progress` (`open`, `closed`)
- `ReportType` (`general`, `incident`), `Severity` (`noImpact`, `normal`, `severe`), `ScopeType` (`vehicleJourney`, `stopPoint`, `line`, or absent), `Planned`
- `ValidityPeriod` with `StartTime` and `EndTime`
- `Summary` and `Description` (text; sometimes one element per language with `xml:lang`)
- `MoreData` on the delivery indicates more results

```xml
<Summary>Rute 880: Informasjon til reisende (oppdatert 09:18)</Summary>
<Description>Prisendring fra 1. januar 2027. ...</Description>
```

## Requirements and caveats

- **Header:** Entur asks for `ET-Client-Name: company-application`. Requests without it worked but can be rate-limited.
- `BNR` is national; filter to Trøndelag lines and stations.
- Many situations are informational, like the price-change notice above. Filtering is needed to keep only real disruptions.
- Of 77 open AtB situations on 2026-12-30: 31 were `general` information, 12 were single cancelled journeys (`vehicleJourney`), 10 were planned, and 8 were unplanned `severe` incidents, mostly closed stops.

## Notes for summarising

- Drop `ReportType=general` items that are not disruptions; keep cancellations and closures.

## In MeshAlerts

- **Source name:** `entur-atb` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/entur.go`
- **Polling:** every 5 minutes; conditional request
- **Kept:** `ReportType=incident`, severity `severe`, not planned, not a single journey, `Progress=open`, and within its validity period. Everything else is dropped.
- **Severity:** `minor` (digest).
- **Header:** `ET-Client-Name: meshalerts-meshalerts` is sent.
- **Other datasets:** only `ATB` is configured. `BNR` (rail) is not yet used.
