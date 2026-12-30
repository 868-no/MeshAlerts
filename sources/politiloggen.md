# Politiloggen (police log)

Operational messages from the police operations centres.

- **Base URL:** `https://api.politiloggen.politiet.no`
- **Docs:** Swagger UI at `/index.html`, spec at `/swagger/v1/swagger.json`
- **Auth:** none
- **Licence:** NLOD 2.0
- **Format:** JSON, plus RSS and Atom feeds
- **Status:** verified 2026-12-30

## Endpoints

| Endpoint | Purpose |
|---|---|
| `GET /messages` | Individual messages, filtered |
| `GET /messages/{id}` | One message |
| `GET /messagethreads` | Messages grouped per incident |
| `GET /messagethreads/{id}` | One incident thread |
| `GET /feeds/rss`, `GET /feeds/atom` | Latest messages as a feed; takes `districts`, `municipalities`, `categories` |
| `GET /categories?language=nb` | Category names |
| `GET /districts/extended` | Districts with their municipalities |
| `GET /messages/export` | All messages as CSV, generated daily |

## Query parameters for `/messages`

- `Districts=Trøndelag` (enum; other values include `MøreOgRomsdal`, `Nordland`, `Innlandet`)
- `Municipalities`, `Categories`, `Ids` (arrays)
- `IsActive` (boolean)
- `DateFrom`, `DateTo` (`yyyy-mm-dd`)
- `SortBy` (`Date`, `Update`, `LastMessageOn`, …), `SortOrder` (`Ascending`, `Descending`)
- `Fields` to limit the response
- `Skip`, `Take` (default 10, max 50)

`/messagethreads` additionally takes `TimeSpanType` (`LastHour`, `LastDay`, …), `DateTimeFrom`, `DateTimeTo` and `Area`. Its `Districts` parameter does not accept the same names as `/messages`: `Districts=Trøndelag` returns 400 "One or more district names are invalid". The accepted form was not found; `DistrictIds` (Trøndelag is `209` in `/districts/extended`) is the likely route but is untested.

## Example

```
GET /messages?Districts=Trøndelag&Take=2
```

```json
{
  "messages": [
    {
      "id": "26gjk2-1",
      "threadId": "26gjk2",
      "category": "Trafikk",
      "district": "Trøndelag Politidistrikt",
      "municipality": "Røros",
      "area": "",
      "isActive": false,
      "text": "Patruljen har sjekket fører. ...",
      "createdOn": "2026-12-30T17:03:03.0235738+00:00",
      "updatedOn": "2026-12-30T17:03:03.0235738+00:00",
      "imageUrl": null,
      "isEdited": false
    }
  ],
  "hasMoreResults": true
}
```

## Requirements and caveats

- **User-Agent:** they ask for `PolitiloggenIntegration AppName (email@example.no)` so they can warn about breaking changes.
- **TLS:** TLS 1.2 support ends 2027-03-01; the client must use TLS 1.3.
- **Stability:** the spec says breaking changes can happen without notice.
- **Wrong host:** `api.politiet.no/politiloggen/v1` does not work.

## Notes for summarising

- Most entries are minor (traffic stops, shoplifting). Filter on `category`.
- `isActive` marks an incident the police are still working on. It is set on new entries of any category, including routine ones (a stolen bag, a traffic stop), and cleared when the incident is closed; typically only a few of the 50 most recent messages have it. It says the incident is open, not that it is serious.
- Group by `threadId` so follow-ups collapse into one incident.
- Fire and rescue incidents with police involvement show up here, which partly covers the missing 110 feed.

## In MeshAlerts

- **Source name:** `politiloggen` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/politiloggen.go`
- **Polling:** every 2 minutes; conditional request
- **Endpoint used:** `/messages?Districts=Trøndelag&Take=50`, grouped by `threadId` in code. The item carries the thread's latest message.
- **Current:** an incident counts as current for 3 hours after its latest message. Incidents are momentary: no "over" message is sent.
- **Severity:** `Brann`, `Redning`, `Savnet`, `Ulykke`, `Sjø` and `Vær` are `minor` (digest). Everything else, including `Trafikk`, is `info` and not published. An entry the police mark `isActive` is raised to `moderate`.
- **Kept on purpose for now:** because `isActive` is set on every new entry, that last rule publishes routine entries (thefts, traffic stops) while they are open. It is left in during testing to generate traffic on the channel, and should be narrowed to the six categories above before others join.
- **User-Agent:** sent in the format the API asks for, `PolitiloggenIntegration MeshAlerts (contact)`.
