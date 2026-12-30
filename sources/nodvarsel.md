# Nødvarsel (national emergency alerts)

The public emergency alerts sent to mobile phones by the police and Sivilforsvaret.

- **Active alerts:** `https://www.nodvarsel.no/rss/rss-aktive-nodvarsler/`
- **Earlier alerts:** `https://www.nodvarsel.no/rss/rss-tidligere-nodvarsler/`
- **Info page:** `https://www.nodvarsel.no/rss/`
- **Auth:** none
- **Format:** RSS 2.0
- **Status:** verified 2026-12-30; the active feed was empty, but the feed of earlier alerts shows the item format

## Response when no alerts are active

```xml
<rss version="2.0">
  <channel>
    <title>RSS Aktive Nødvarsler</title>
    <link>https://www.nodvarsel.no/rss/rss-aktive-nodvarsler/</link>
  </channel>
</rss>
```

## Item format

Seen in the feed of earlier alerts; the active feed is assumed to use the same.

```xml
<item>
  <guid isPermaLink="true">https://www.nodvarsel.no/tidligere-varsler/nodvarsel-fra-trondelag-politidistrikt/</guid>
  <link>https://www.nodvarsel.no/tidligere-varsler/nodvarsel-fra-trondelag-politidistrikt/</link>
  <title>Nødvarsel fra Trøndelag politidistrikt.</title>
  <description>Nødvarsel fra Trøndelag politidistrikt.</description>
  <a10:updated>2026-12-10T20:56:42Z</a10:updated>
</item>
```

- **The feed carries only a headline.** `description` repeats `title`. The alert's wording is on the page the item links to, for example: "Det er kraftig brann i Trondheim Spektrum. Røyk fra stedet sprer seg …".
- **There is no location field.** The page says the alert applies to "the area marked on the map"; the place is only named in the text, if at all. One earlier alert was titled just "Brann på ferge".
- The feed starts with a byte-order mark, which strict XML parsers reject.

## Caveats

- The feed is national and has no machine-readable location, so filtering to Trøndelag can only be done on the text.
- The page layout is not an API and can change.
- That the active feed links to pages with the same layout as earlier alerts is an assumption; it could not be observed.
- Licence terms were not checked.

## Notes for summarising

- Highest priority of all sources: publish immediately and in full.

## In MeshAlerts

- **Source name:** `nodvarsel` (for `MESHALERTS_SOURCES`)
- **Code:** `internal/source/nodvarsel.go`
- **Polling:** every minute; unconditional
- **Full text:** for each item the linked page is fetched and the alert's wording is extracted from between the "Tid:" line and the standing advice at the end. If that fails, the headline alone is used.
- **Scope:** an alert is passed on only if its headline or text mentions Trøndelag or one of the district's municipalities (the list is in `nodvarsel.go`). An alert naming only a neighbourhood or a ferry would be missed. Passing on every national alert is the alternative; this is an open decision in `ARCHITECTURE.md`.
- **Publishing:** `extreme`, sent at once, verbatim, split over up to four messages. Never reworded by the language model.
