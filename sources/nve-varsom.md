# NVE / Varsom (flood, landslide, avalanche)

Natural-hazard warnings from NVE, the service behind varsom.no.

- **Base URL:** `https://api01.nve.no/hydrology/forecast`
- **Auth:** none
- **Licence:** NLOD (credit NVE / Varsom)
- **Format:** JSON
- **Status:** verified 2026-12-30

## Flood

```
GET /flood/v1.0.10/api/Warning/County/50/1
```

The path ends in county number and language key (`1` = Norwegian). Returns one entry per municipality and day.

## Landslide

```
GET /landslide/v1.0.10/api/Warning/County/50/1
```

Same shape as flood, plus `LandSlideTypeList`.

Fields seen in both: `MunicipalityList` (`Id`, `Name`), `ActivityLevel` (`1` = green, higher is more severe), `ValidFrom`, `CapStatus`, `CountyList`.

## Avalanche

```
GET /avalanche/v6.3.0/api/Region/
GET /avalanche/v6.3.0/api/AvalancheWarningByRegion/Simple/{regionId}/1/
```

- Warnings are per avalanche region, not per county.
- `Region/` lists all regions with polygons (about 350 kB).
- Trollheimen is region `3022` (verified). The other regions covering Trøndelag still need to be picked from the region list.

Fields seen: `RegionName`, `DangerLevel` (1–5), `ValidFrom`, `ValidTo`, `MainText`, `PublishTime`, `NextWarningTime`.

```json
{
  "RegionId": 3022,
  "RegionName": "Trollheimen",
  "DangerLevel": "2",
  "ValidFrom": "2026-12-30T00:00:00",
  "MainText": "Vær varsom i terreng som har samla fokksnø. ..."
}
```

## Caveats

- Flood and landslide responses are large (about 125 kB each) because every municipality is listed even at level 1. Filter to `ActivityLevel` 2 or higher.
- Version numbers are part of the path and change over time.
- Avalanche warnings are seasonal.
- Timestamps (`ValidFrom`, `ValidTo`) have no time zone; they are Norwegian local time.
- Flood and landslide return one entry per municipality per day, three days ahead (114 entries for Trøndelag's 38 municipalities).

## Notes for summarising

- Only publish level 2 and above for flood and landslide, and level 3 and above (or changes) for avalanche.

## In MeshAlerts

- **Source name:** `nve-flood`, `nve-landslide`, `nve-avalanche` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/nve.go`
- **Polling:** every 30 minutes (flood, landslide) and every hour (avalanche); flood and landslide use conditional requests
- **Flood and landslide:** the per-municipality list is reduced to one item per kind: the highest level in force and the municipalities at that level. Level 2 (yellow) is `moderate`, 3 (orange) `severe`, 4 (red) `extreme`. Level 1 produces nothing.
- **Avalanche:** today's warning per region. Danger level 3 is `moderate`, 4 `severe`, 5 `extreme`; levels 1 and 2 produce nothing.
- **Regions:** only Trollheimen (`3022`) is configured, in `cmd/meshalerts/main.go`. The other regions covering Trøndelag are still to be added.
