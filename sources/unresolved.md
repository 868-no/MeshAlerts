# Sources without a usable feed (so far)

## Fire and rescue: Midt-Norge 110-sentral

- Covers Trøndelag plus Os (Innlandet) and Bindal (Nordland).
- Website `https://110trondheim.no/` has no incident feed.
- No X account was found. The only channel is a small Facebook page, which is not practical to read automatically.
- **Substitute:** fire and rescue incidents with police involvement appear in [politiloggen.md](politiloggen.md), where the `Brann` and `Redning` categories are published in the digest.

## Air quality: NILU

- `https://api.nilu.no/aq/utd?areas=Trondheim` returned 401, so it needs a key. How to get one was not looked into.
- **Alternative, untested:** MET's `https://api.met.no/weatherapi/airqualityforecast/0.1/`.

## Maritime: Kystverket navigational warnings

- No confirmed API was found.
- BarentsWatch (`https://developer.barentswatch.no`) offers open APIs with registration under NLOD, but whether navigational warnings are included is unconfirmed.
- MET's `coast_no` and `sea_no` text forecasts cover marine weather; see [met-textforecast.md](met-textforecast.md).

## Telecom outages: Telenor, Telia

- Not investigated. From memory there are only web status pages, no open API.

## Water outside Trondheim and Stjørdal

- Each municipality has its own arrangement. Those using Gemini Varsling can be read the same way as Trondheim once the team name is known; see [trondheim-water.md](trondheim-water.md).

## Statens vegvesen

- Not unresolved, but blocked on registration; see [vegvesen-datex.md](vegvesen-datex.md).

## Documented but not implemented

- MET text forecast and power price are daily summaries and wait for a once-a-day slot in the publisher; see [met-textforecast.md](met-textforecast.md) and [power-price.md](power-price.md).
- Bane NOR rail deviations are available through Entur (`BNR`) but not configured; see [entur-siri-sx.md](entur-siri-sx.md).
