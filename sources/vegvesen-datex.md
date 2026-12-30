# Statens vegvesen DATEX II (roads)

Traffic messages from the Norwegian Public Roads Administration: accidents, closures, mountain-pass status, roadworks, plus road weather and travel times.

- **Endpoint tried:** `https://datex-server-get-v3-1.atlas.vegvesen.no/datexapi/GetSituation/pullsnapshotdata` (returned 401 without credentials; this URL is from memory and should be confirmed in the docs)
- **Docs:** `https://www.vegvesen.no/fag/teknologi/apne-data/et-utvalg-apne-data/datex/`
- **Catalogue entry:** `https://dataut.vegvesen.no/en/dataservice/trafikkmeldinger-api`
- **Auth:** username and password (HTTP Basic), issued on request
- **Licence:** NLOD; credit "Data fra Statens vegvesen"
- **Format:** DATEX II 3.1 XML, pull only
- **Status:** not yet accessed; registration needed

## Getting access

- Order through the form at `https://www.vegvesen.no/fag/teknologi/apne-data/et-utvalg-apne-data/datex/bestille-tilgang-til-datex/`.
- It is free. Vegvesenet creates the credentials and uses the registration to warn about upgrades.
- The form is sent as unencrypted email.
- Credentials are confidential and must not be passed on.
- Contact: Team DATEX, `datex@vegvesen.no`.

## Publications

From the documentation: traffic messages (situations), weather data, weather forecasts, webcam images and travel times.

## Caveats

- Use version 3.1. Version 2.0 is being phased out and 3.6 is in early testing.
- The feed is national; filter to Trøndelag by county or road reference. How location is encoded has not been examined.
- Technical specifications are in the `datex2-spesifications` repository on `git.vegvesen.no`.

## Notes for summarising

- Closures of main roads (E6, E14, E39) and mountain passes matter most; routine roadworks should be dropped.
- Suggested polling: every 2–5 minutes once access is in place.

## In MeshAlerts

Not implemented. Access has not been ordered yet.
