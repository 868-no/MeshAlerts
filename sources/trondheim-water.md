# Trondheim kommune water notices (Gemini Varsling)

Water shutoffs, pressure reductions and similar notices that Trondheim bydrift sends to residents by SMS. This is the backend of the public page at `https://notify.geminisuite.com/trondheimvarsling/public`.

- **Auth:** none for the public endpoints
- **Licence:** not stated
- **Format:** JSON
- **Status:** verified 2026-12-30; undocumented, found in the site's JavaScript

## List

```
GET https://notify.geminisuite.com/api/public/notification/all/trondheimvarsling?simulation=false
```

- Returned 145 notices (about 185 kB), newest first.
- Keys: `id`, `name`, `status`, `startDate`, `estimatedLocation` (`lat`, `long`), `polygons`, `points`, `isPublic`, `content`.
- Statuses seen: `Completed` (137), `Stopped` (8). `Completed` appears to mean the notice was sent, not that the work is finished; the notice from the same day already had it.

Recent titles:

- "Planlagt arbeid på privat vannledningsnett Almevegen 30. desember 2026"
- "Akutt avstenging i Øvre alle 21. desember 2026"
- "Redusert trykk Tanem m/omegn"

## Detail

```
GET https://notify.geminisuite.com/api/public/notification/trondheimvarsling/{id}
```

Adds `publicExpiresAtUtc` and a `content` object with `title` (template name), `nameText`, `smsContent`, `emailContent`, `voiceContent` and `publicContent`.

```json
{
  "title": "Planlagt arbeid på privat vannledningsnett Almevegen 30. desember 2026",
  "status": "Completed",
  "startDate": "2026-12-30T10:40:40.304+00:00",
  "content": {
    "title": "Privat nett - planlagt arbeid uten vanntank",
    "smsContent": "Melding fra Trondheim kommune. På grunn av arbeid på privat vannledningsnett i Almevegen , vil vannet stenges 30. desember 2026 fra klokken 12:15 til 13:15. ..."
  }
}
```

## Other municipalities

- The last path segment is a team name. `stjordalvarsling` also returns data.
- Unknown team names return `[]` with HTTP 200, so guessing cannot tell a wrong name from a quiet municipality. Find each municipality's team name from the link on its own website.
- Municipalities that use a different notification vendor are not covered.

## Caveats

- Undocumented and can change without notice.
- The actual time window of a shutoff is only in the free text, not in a field.
- Notices are often very local (one street). The polygons can be used to judge size.
- Paths under `/api/notification/...` need login and return 401.

## Notes for summarising

- Titles starting with "Akutt" are unplanned and matter most.
- `smsContent` is already short; strip the greeting and sign-off.

## Other municipalities in Trøndelag

Checked 2026-12-30. The service has a second public endpoint that says whether a customer exists, which the notice list does not (it answers `[]` for unknown names too):

```
GET https://notify.geminisuite.com/api/public/settings?TeamName={team}
```

It answers 200 with the customer's map settings, or 404. Team names follow the pattern `{municipality}varsling`, with `ø`→`o`, `å`→`a`, `æ`→`a` and no spaces or hyphens. Probing that pattern and others for all 38 municipalities gave:

| Municipality | Team | Public notices on 2026-12-30 |
|---|---|---|
| Trondheim | `trondheimvarsling` | 145, newest the same day |
| Stjørdal | `stjordalvarsling` | 6, newest 2026-10-23 |
| Nærøysund | `naroysundvarsling` | 1, from 2026-12-15 ("Akutt vannstans – rørbrudd") |
| Frøya | `froyavarsling` | none |
| Rennebu | `rennebuvarsling` | none |
| Midtre Gauldal | `midtregauldalvarsling` | none |
| Melhus | `melhusvarsling` | none |
| Skaun | `skaunvarsling` | none |
| Malvik | `malvikvarsling` | none |
| Frosta | `frostavarsling` | none |
| Indre Fosen | `indrefosenvarsling` | none |
| Heim | `heimvarsling` | none |
| Hitra | `hitravarsling` | none |
| Ørland | `orlandvarsling` | none |
| Åfjord | `afjordvarsling` | none |
| Orkland | `orklandvarsling` | none |

- **The thirteen with no notices** are customers of the system, but their public list is empty. Whether they send notices without publishing them, or have sent none, cannot be told from outside. Polling them costs one request each and would pick up notices if they start publishing.
- **Not found under any name tried:** Steinkjer, Namsos, Levanger, Verdal, Inderøy, Snåsa, Oppdal, Røros, Holtålen, Selbu, Tydal, Meråker, Osen, Flatanger, Overhalla, Høylandet, Grong, Namsskogan, Røyrvik, Lierne, Leka, Rindal. They may use another team name or another system. Meråker's website says it uses Varsling 24, a different product with no public list found.
- A general web search and a scan of the municipal websites found no public notice list for any of these.

## In MeshAlerts

- **Source name:** `water` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/water.go`
- **Polling:** every 5 minutes; unconditional (one request per municipality, sixteen in all); if any one request fails, the whole cycle is retried
- **Municipalities:** all sixteen in the table above, set in `waterTeams` in `cmd/meshalerts/main.go`.
- **Endpoint used:** the list only. The detail endpoint, with the SMS text, is not fetched; the notice's name is used as the message.
- **Severity:** notices whose name starts with "Akutt" are `minor` (digest). All others, i.e. planned work, are `info` and not published, since those affected were already told by SMS.
- **Current:** a notice counts as current for 12 hours after it was sent. Notices are momentary: no "over" message is sent.
