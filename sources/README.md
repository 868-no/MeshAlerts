# Message sources for Trøndelag

One file per source. Everything marked "verified" answered with real data on 2026-12-30. The last column says whether MeshAlerts reads the source today; each file ends with an "In MeshAlerts" section describing how.

| Domain | Source | File | Access | Status | In MeshAlerts |
|---|---|---|---|---|---|
| Police | Politiloggen | [politiloggen.md](politiloggen.md) | Open, documented | Verified | Yes |
| Weather warnings | MET MetAlerts | [met-metalerts.md](met-metalerts.md) | Open, documented | Verified | Yes |
| Weather text | MET Textforecast | [met-textforecast.md](met-textforecast.md) | Open, documented | Verified | No |
| Flood, landslide, avalanche | NVE / Varsom | [nve-varsom.md](nve-varsom.md) | Open, documented | Verified | Yes; one avalanche region |
| Emergency alerts | Nødvarsel | [nodvarsel.md](nodvarsel.md) | Open RSS | Verified (empty) | Yes |
| Public transport | Entur SIRI-SX | [entur-siri-sx.md](entur-siri-sx.md) | Open, documented | Verified | Yes; AtB only |
| Roads | Statens vegvesen DATEX II | [vegvesen-datex.md](vegvesen-datex.md) | Free, needs registration | Not yet accessed | No |
| Power outages | Tensio | [tensio-outages.md](tensio-outages.md) | Open, undocumented | Verified | Yes |
| Water | Trondheim kommune (Gemini Varsling) | [trondheim-water.md](trondheim-water.md) | Open, undocumented | Verified | Yes; 16 municipalities |
| Power price | hvakosterstrommen.no | [power-price.md](power-price.md) | Open, documented | Verified | No |
| Fire, telecom, maritime, air quality | — | [unresolved.md](unresolved.md) | — | No usable feed found yet | No |

## Common conventions

- **County and municipality codes:** Trøndelag is county `50`; municipalities are `50xx` (Trondheim `5001`, Malvik `5031`).
- **User-Agent:** MET and Politiloggen ask for an identifying User-Agent with contact info. Entur wants an `ET-Client-Name` header. MeshAlerts sends `MeshAlerts/<version> (<MESHALERTS_CONTACT>)` everywhere, Politiloggen's own format to Politiloggen, and the Entur header to Entur.
- **Polling:** `If-Modified-Since` / `ETag` are used where a source makes a single request; otherwise an unchanged response is detected by hashing. The interval used is in each file.
- **Severity:** each file's "In MeshAlerts" section gives the mapping to the common scale, which is defined in `ARCHITECTURE.md`.
- **Water in other municipalities:** sixteen Trøndelag municipalities are customers of the same notice system and all are polled, but only Trondheim, Stjørdal and Nærøysund have published anything; see [trondheim-water.md](trondheim-water.md).
- **Undocumented backends:** Tensio and Gemini Varsling were found by reading the sites' JavaScript. They can change without notice and state no licence terms.
