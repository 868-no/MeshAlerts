# Power price (hvakosterstrommen.no)

Hourly spot prices for electricity. Not an alert source, but usable for a daily line in the summary.

- **URL:** `https://www.hvakosterstrommen.no/api/v1/prices/{YYYY}/{MM}-{DD}_NO3.json`
- **Docs:** `https://www.hvakosterstrommen.no/strompris-api`
- **Auth:** none
- **Format:** JSON array, one entry per hour
- **Status:** verified 2026-12-30

`NO3` is the price zone covering Trøndelag.

## Response

```json
[
  {
    "NOK_per_kWh": 1.29459,
    "EUR_per_kWh": 0.1218,
    "EXR": 10.6288,
    "time_start": "2026-12-30T00:00:00+01:00",
    "time_end": "2026-12-30T01:00:00+01:00"
  }
]
```

## Caveats

- Prices exclude VAT and grid fees, from memory of the service's documentation; confirm there.
- Next-day prices are published in the early afternoon, also from memory.
- Third-party service; terms ask for a credit link. Check the docs page.

## Notes for summarising

- One line per day: average, cheapest and most expensive hour.
- Suggested polling: once a day.

## In MeshAlerts

Not implemented. This is a daily summary, not an event, and the publisher has no once-a-day slot yet.
