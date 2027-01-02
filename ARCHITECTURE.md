# MeshAlerts architecture

MeshAlerts collects messages from local authorities and public services in Trøndelag and publishes a summary on a dedicated Meshtastic channel.

The sources are documented in [sources/](sources/README.md). This document describes how the system is put together. The pipeline described here is implemented; what exists and what is still missing is listed under [Status](#status). The chosen language, store and container setup are under [Implementation](#implementation); choices not yet made are listed under [Open decisions](#open-decisions).

## Principles

- **Fetching and publishing are separate stages.** Sources are polled on their own schedules. What goes on air is decided by events and a publishing policy, never by the poll cycle.
- **Airtime is the scarce resource.** API calls are cheap; Meshtastic messages are small (roughly 200 bytes) and the channel is slow. Everything downstream of the store exists to send less.
- **State is persistent.** A restart must not re-broadcast anything.

## Overview

```
 sources            fetch                 store               publish
┌─────────┐   ┌───────────────┐   ┌─────────────────┐   ┌─────────────────┐
│ police  │   │ scheduler     │   │ source state    │   │ policy          │
│ weather │──▶│ fetchers      │──▶│ items           │──▶│ summariser (+AI)│──▶ Meshtastic
│ power   │   │ normalisers   │   │ publish record  │   │ queue + limiter │    channel
│ water … │   └───────────────┘   └─────────────────┘   └─────────────────┘
└─────────┘                          │ change events ▲
                                     └───────────────┘
```

1. The **scheduler** decides when each source is due.
2. A **fetcher** per source retrieves data and a **normaliser** turns it into common items.
3. The **store** compares items with what it already has and emits change events.
4. The **publisher** decides which events go on air, when, and in what form.

## Fetching

Almost none of the sources offer push, so they are polled. Entur is the one known exception (SIRI subscriptions to a callback URL, from memory of its docs); it is polled like the rest unless a public endpoint is hosted anyway.

### Scheduler

- **Per-source intervals.** Each source has its own base interval, given in its file under `sources/`: from one minute for emergency alerts to an hour for avalanche warnings.
- **Adaptive.** While a source has active items of its own it is polled twice as often, though not more often than once a minute. One source being active does not yet speed up the others.
- **Jitter.** Start-up is staggered over ten seconds and every delay varies by ±10 %, so sources are not all polled on the same second.
- **Backoff.** A failing source's delay doubles with each consecutive failure, up to one hour, and returns to normal on the first success.

### Fetchers

- **Conditional requests.** Send `If-Modified-Since` / `ETag` where the source supports it, so an unchanged source costs one 304.
- **Body hash.** For sources without those headers, hash the response and skip processing when it is unchanged.
- **Single-request sources only.** Both techniques apply where a source makes one request per cycle. Sources that make several (Tensio, avalanche, water, emergency alerts) fetch unconditionally and rely on the store's item comparison.
- **Limits.** Requests time out after 30 seconds, a whole cycle after two minutes, and a response over 16 MB is rejected.
- **No lost updates.** If a response was fetched but could not be stored, its remembered state is dropped so the next cycle does not skip it as unchanged.
- **Identification.** Send the User-Agent and headers each source asks for (see `sources/README.md`). The contact address comes from `MESHALERTS_CONTACT`, which is required.

### Normalisers

Each source has its own format (JSON, GeoJSON, CAP, SIRI XML, RSS). A normaliser per source maps it to a common item:

| Field | Meaning |
|---|---|
| `source` | Which source it came from |
| `source_id` | The source's own ID (`threadId`, `eventid`, notice `id`, CAP identifier) |
| `category` | Police, weather, power, water, transport, … |
| `severity` | A common scale mapped from the source's own (warning colour, danger level, customers affected) |
| `area` | Municipality or place name |
| `title` | Short label: the kind of warning, the log category, the outage type and size |
| `text` | The source's text |
| `starts`, `ends` | Validity or expected restore time, where given |
| `active` | Whether it is ongoing |
| `momentary` | Whether it reports something that happened, as opposed to a lasting state (see below) |

The severity scale has five levels, defined in `internal/item`:

| Level | Meaning | Examples |
|---|---|---|
| `info` | Routine; never published | Most police log entries, planned water work, outages under 20 customers |
| `minor` | A line in the digest | Fire or rescue in the police log, urgent water shutoff, outage of 20+ customers, closed bus stop |
| `moderate` | Digest | Yellow weather, flood or landslide warning; avalanche danger 3; outage of 200+ customers |
| `severe` | Sent at once | Orange warning; avalanche danger 4; outage of 1000+ customers |
| `extreme` | Sent at once | Red warning; avalanche danger 5; national emergency alert |

An item can also be marked **momentary**: a report of something that happened (a police log entry, a water notice) as opposed to a state that lasts (a warning, an outage). A momentary item going quiet is not an event, so no "over" message is sent for it.

## Store

Three kinds of state, each answering a different question.

### Source state: has anything changed since last time?

- `ETag` and `Last-Modified` from the last response
- Hash of the last response body
- Time of the last successful fetch
- Failure count, for backoff

### Items: is this new, changed, or gone?

- `source` and `source_id` as the key
- A hash or copy of the fields that matter, so an escalation is seen as a change and not as a new item
- First-seen and last-seen times

Comparing a fetch with the stored items yields the change events:

| Event | Condition |
|---|---|
| `new` | ID not seen before |
| `changed` | ID known, relevant fields differ (for example higher severity) |
| `resolved` | Item marked inactive, or missing from a list of ongoing items |

Most feeds do not announce endings, so disappearance from an "ongoing" list is how a resolution is detected.

### Publish record: what have we told the mesh?

- Whether an item was published, when, at what severity, and the text it had then

This prevents re-broadcasting after a restart and allows "resolved" to be sent only for things that were actually announced.

### Rules

- **First run.** On first contact with a source, the store is seeded silently. Only later changes produce events.
- **Not announced on arrival.** An item that is already over when first seen is stored without an event.
- **Expiry.** Every six hours, ended items not seen for 7 days are removed, and publish records older than 30 days are removed unless their item is still active. That way a long-running item, such as a week-long flood warning, is not announced twice.
- **After an end.** When an "over" message has been sent, the item's publish record is cleared, so a recurrence is announced again.

## Publishing

### Policy

Each event is routed one of three ways:

- **Immediate.** Severity `severe` or `extreme`, and every emergency alert: an orange or red warning, an outage of 1000+ customers.
- **Digest.** Severity `minor` or `moderate`, batched and sent every 5 minutes (`MESHALERTS_DIGEST_EVERY`). Most severe first, at most three messages; what does not fit is left out and stays unannounced. Each item is one line, what and where. A digest with a single item carries that item's own text as well, shortened between words to fit.
- **Dropped.** Severity `info`: routine police log entries, planned water work, small outages, informational transit notices.

Further rules:

- **No repeats, but news goes out.** An item already announced is mentioned again if its severity rises, or if the source's own text has changed: a follow-up in the police log, a new cause for an outage. The second case goes out as `Oppdatering: …` with the new text, also in a digest of several items, and even if the item has since fallen below the digest level. A change only in the title, times, severity, case or spacing is not news.
- **Ends.** An "over" line goes in the digest, and only for items that were announced.
- **Short-lived items.** Something that begins and ends between two digests is not mentioned at all.

How each source maps to severity is in the "In MeshAlerts" section of its file under `sources/`. The mappings are in code, not configuration.

### Summariser

Turns one event, or a batch, into text that fits a Meshtastic message. There are two implementations behind one interface.

```
event ──▶ template ──▶ text ─────────────────────────────┐
              │                                          ▼
              └──▶ model (if reachable) ──▶ guards ──▶ pass? ──▶ queue
                                               │ fail
                                               └──▶ use template text
```

#### Templates (mandatory)

- A fixed format per category, for example `Strøm: Rennebu, 12 kunder, ventet tilbake 14:00`.
- Hard truncation to the message limit.
- Always produced. This is the baseline and the fallback, so the system is complete without a model.

#### Model (optional)

Used when AI inference is reachable. It rewrites or condenses the same event; if it is down, slow or returns something unusable, the template text is sent instead.

- **Good fit:** shortening long free text (police log entries, water notices, text forecasts) so that it fits in one message with as much of its detail as possible.
- **Not its job:** deciding whether something is published, or its severity. Those stay rule-based in the policy, so a missing or wrong model never suppresses or invents an alert.
- **Emergency alerts bypass it.** National emergency alerts are sent verbatim, split across messages if needed.
- **Urgent messages do not wait for it.** Immediate events are sent from the template at once.

#### Guards on model output

| Guard | Rule | On failure |
|---|---|---|
| Length | Measured in bytes after UTF-8 encoding, not characters; æ, ø and å take two bytes each | Retry once with a stricter instruction, then use the template |
| Facts | Every number in the output, and every capitalised word that does not start a sentence, must also occur in the source text. A compound written from source words of three letters or more is accepted ("Snøscooterulykke" for "ulykke med snøscooter") | Use the template |
| Timeout | 60 seconds by default; Strata's answers took 13–17 seconds | Use the template |

One packet carries at most 233 bytes of text (`DATA_PAYLOAD_LEN` in the protobuf definitions, v2.8.4). The service defaults to 200 and refuses a configured limit above 233.

The fact guard catches invented times, counts and place names. It does not catch a false claim built only from words and numbers that are in the source, or a new name placed first in a sentence. Because the decision to publish never depends on the model, the worst case is a badly worded message about a real item.

The model shortens; it does not rewrite. It is asked only when a digest holds a single item whose text is too long to send whole, and told to keep the source's own words, drop the least important parts first, and still give a true picture of the event. The request states how many words must go, since a model cannot count bytes. Text that fits is sent as it is. Messages sent at once, digests of several items and emergency alerts never go to the model. If its answer fails a check, the text is cut off at the limit instead.

#### Integration

- **Endpoint.** An OpenAI-compatible HTTP endpoint with configurable URL and model name, so the code does not depend on which server runs at home.
- **Availability.** Checked per request; failure is normal and silent, not an error state.
- **Isolation.** The model receives the text to condense and nothing else. Source text is treated as data; the model has no tools and cannot act.
- **Cache.** Accepted output is cached in the store, keyed by model, size limit and input text, so the same digest is never sent to the model twice and a restart does not regenerate it. Entries are removed after 7 days.
- **Reasoning models.** The request allows 2000 output tokens, because a reasoning model's thinking counts against the limit; an answer cut off by the limit is treated as a failure.
- **Configuration.** `MESHALERTS_AI_URL`, `MESHALERTS_AI_MODEL`, `MESHALERTS_AI_TOKEN` (or `MESHALERTS_AI_TOKEN_FILE` for a mounted secret) and `MESHALERTS_AI_TIMEOUT` (default 60 seconds). The step is off when the URL is empty.

### Queue and rate limiter

- Outgoing messages go through a queue with a minimum gap between transmissions (30 seconds, `MESHALERTS_MIN_GAP`).
- Immediate messages jump ahead of digests.
- A failed send stays queued and is retried after the gap.
- A message that waits too long is dropped, not sent late: after 30 minutes for immediate messages, 2 hours for digests.
- An item is recorded as published only once its message has actually been sent.
- In dry-run mode (`MESHALERTS_DRY_RUN=true`, the default) the queue works the same but messages are logged instead of transmitted.

### Meshtastic output

Messages are sent to one dedicated channel through a dedicated Meshtastic node, which the service reaches over TCP.

- **Connection.** The node is on the network (WiFi or Ethernet) and the service connects to its client API over TCP with its own small client (see [Meshtastic client](#meshtastic-client)). Host and port are configuration. This lets the node sit where the antenna is good and the service run elsewhere.
- **Interface.** The publisher uses one small "send text to channel" interface, so the transport can be replaced (serial, MQTT) without touching the rest.
- **A connection per message.** The service connects when it has a message to send, waits for the node to report the message queued, and disconnects. It holds no connection between messages. At start-up it connects once, without sending, to report whether the node is reachable and has the channel. If a send fails the message stays queued and is retried after the minimum gap; queued messages that have gone stale are dropped rather than sent late.
- **Why not a standing connection.** The node in use is a MeshMonitor virtual node, which closed an idle connection about once a minute whatever the client did. Each connection starts with a download of the node's configuration (about 35 kB, under a second on the local network), which is a small price at a few messages an hour.
- **Channel.** A secondary channel with its own name and key on the sending node. Nodes that add the channel show the alerts; others still relay them.
- **Shared airtime.** A secondary channel uses the same frequency and modem preset as the primary, so alerts compete with all other mesh traffic and count against the regional duty-cycle limit. This is why the rate limiter and drop policy exist.
- **No delivery guarantee.** Broadcasts get no end-to-end acknowledgement, only an implicit one when a neighbour rebroadcasts. The service treats a message as sent when the node reports it queued. Repeating urgent messages is not implemented.
- **Hop limit.** Decides how far alerts spread and how much airtime they cost across the mesh.

The Meshtastic behaviour described here is from general knowledge of the platform and should be checked against the firmware in use.

## Implementation

### Language

Go. The service is a single static binary, which keeps the container small (27 MB as built, most of it the SQLite engine and the generated protobuf code), and the standard library covers most of what is needed.

| Need | Solution |
|---|---|
| HTTP fetching, conditional requests | `net/http` |
| JSON, XML (SIRI, CAP), RSS | `encoding/json`, `encoding/xml` |
| Scheduler | One goroutine per source with a timer; no library |
| Model call | Plain HTTP POST to the OpenAI-compatible endpoint; no SDK |
| Store | SQLite through `modernc.org/sqlite` |
| Meshtastic | Own client on generated protobufs |

No web framework: this is a long-running worker, not a web service.

### Layout

| Path | Contents |
|---|---|
| `cmd/meshalerts` | Entry point: wiring, the source list, helper commands |
| `internal/config` | Environment configuration and validation |
| `internal/item` | The common item and the severity scale |
| `internal/fetch` | HTTP client with conditional requests |
| `internal/source` | One fetcher and normaliser per source, with recorded test data |
| `internal/sched` | Scheduler |
| `internal/store` | SQLite state and change detection |
| `internal/publish` | Policy, templates, digest, queue |
| `internal/ai` | Optional language-model step |
| `internal/mesh` | Meshtastic client; `meshpb` is generated |
| `third_party/meshtastic` | Vendored protobuf definitions |
| `sources/` | Documentation of each data source |

### Store

A single SQLite file, accessed through `modernc.org/sqlite`. That driver is SQLite in pure Go, so the binary stays static and no C toolchain is needed in the build. SQLite was chosen over a key-value store so the state can be inspected with ordinary tools.

### Meshtastic client

There is no official Go client, so the service carries its own, limited to what it needs. The framing and port were checked against the Meshtastic client API documentation, and the message layouts against the protobuf definitions. Besides the tests against a simulated node, it has listed the channels of a real node and sent a test message that was received over the air on another node (2026-12-30).

- **Protobufs.** The official `.proto` files are vendored in `third_party/meshtastic` at v2.8.4 and Go code is generated from them with `make proto`. Nothing is hand-written, so following a newer firmware is a version bump. Only `mesh.proto` and what it imports are included; `admin.proto` is left out, so the binary contains no message type that could configure a node. The definitions are GPL-3.0 licensed.
- **Framing.** Each message on the TCP stream is a 4-byte header (two magic bytes, then a 2-byte length) followed by a protobuf. The default port is 4403.
- **Handshake.** Send a `ToRadio` with `want_config_id`, then read `FromRadio` messages until the matching "config complete". This yields the channel list, so the channel is configured by name and resolved to an index. This is read-only. If the channel is missing the service logs an error, sends nothing and retries every five minutes; it never creates it.
- **Send-only.** One function writes to the node, and it is only ever given a configuration request, a heartbeat or a text packet. A test asserts that nothing else reaches the node.
- **Sending.** A `ToRadio` wrapping a `MeshPacket` addressed to broadcast, with channel index, hop limit and a `Data` payload on the text-message port.
- **Keepalive.** The client still sends a heartbeat every minute, but with a connection per message it rarely lives long enough to send one.
- **Reading.** The `FromRadio` stream is drained continuously even though the service only sends. Queue-status messages in it show whether the radio accepted a packet.

### Container

- **Build.** Multi-stage, compiled with `CGO_ENABLED=0`.
- **Runtime image.** `distroless/static`, which includes CA certificates for HTTPS. The time-zone data is embedded in the binary.
- **User.** Non-root.
- **State.** The SQLite file on a mounted volume. It is the only thing that must survive a restart.
- **Configuration.** Environment variables, read from `.env` by compose; `.env.example` describes each one. Invalid values stop the service at start-up with all problems listed. `.env` holds the model token and is ignored by git.
- **Networking.** Outbound only (the sources, the node, the model endpoint). No published ports and no device access.
- **Health check.** `meshalerts -healthcheck` reads the database and fails if no source has fetched successfully in the last 30 minutes. It does not yet look at the node connection.
- **Compose.** One service plus the volume, with a read-only root filesystem and all capabilities dropped.

### Tooling

Everything runs through the `Makefile`, with tool versions pinned there, so local runs and CI are the same.

| Target | What it does |
|---|---|
| `make lint` | `golangci-lint`: formatting, `govet`, `staticcheck`, `errcheck`, `gosec`, `revive` and others (see `.golangci.yml`) |
| `make test` | Tests with the race detector |
| `make audit` | `govulncheck` (known vulnerabilities), `gitleaks` (secrets), `go mod verify` |
| `make image` | `hadolint` on the Dockerfile, build, then a `trivy` scan of the image |
| `make proto` | Regenerates the Meshtastic protobuf code |
| `make hooks` | Installs the pre-commit hook that runs `make lint` |

GitHub Actions (`.github/workflows/ci.yml`) runs lint, test and audit on every push and pull request and once a week. Dependabot watches Go modules, Actions and the Docker base image. When those pass, it builds the image for amd64 and arm64 and, for pushes to `main` and version tags, publishes it to `ghcr.io/868-no/meshalerts`.

## Status

Implemented and tested:

- Scheduler, conditional fetching, store, change detection, silent first-run seeding.
- Sources: Nødvarsel, MET MetAlerts, Politiloggen, Tensio, NVE flood and landslide, NVE avalanche, water notices (16 municipalities), Entur (AtB).
- Publisher: policy, templates, digest, rate-limited queue, stale-message expiry.
- Meshtastic client over TCP, send-only, connecting per message. Verified on real hardware.
- Optional language-model step with guards, fallback and cache. Verified against Strata; answers take 13–17 seconds, so the default timeout is 60 seconds.
- Helper commands: `meshalerts -channels` lists a node's channels, `meshalerts -send "text"` sends one message.
- Container image and compose file.

Not done yet:

- **Tuning.** The service went live on 2026-12-30 with only the owner on the channel. The thresholds, the digest interval and the police categories have not been adjusted against real traffic yet.
- **Statens vegvesen DATEX.** Waiting for credentials.
- **Power price and text forecast.** These are daily summaries, not events, and need a once-a-day slot that the publisher does not have yet.
- **Adaptive polling across sources.** A source polls faster while it has active items itself; one source does not yet speed up another.
- **Repeat of urgent messages.**
- **Per-source thresholds in configuration.** The severity mappings are in code.
- **Avalanche regions.** Only Trollheimen (3022) is configured.

## Open decisions

- **Emergency alert scope.** Alerts are currently passed on only if they mention Trøndelag or one of its municipalities. An alert that names only a neighbourhood or a ferry would be missed; the alternative is to pass on every national alert.
- **Licence.** The vendored Meshtastic definitions are GPL-3.0, which constrains the licence of a published repository or image.
- **Message language.** Norwegian, as the sources are, or something else.
- **Channel policy.** Whether the channel's key is published or limited to a group, the hop limit (now 3), and whether urgent messages are repeated. (Decided: the node is reached over TCP and the channel is named `Alerts`.)
- **Tuning** of the digest interval and the severity mappings, once there is real traffic to judge by.
- **Geographic scope.** All of Trøndelag, or weighted towards where the mesh has coverage.
- **Permission.** Whether to ask Tensio and the municipalities before republishing from their undocumented backends.
- **Hosting.** It currently runs under Docker on the development machine. Where it should run permanently, and whether that has a public endpoint (which would allow Entur push), is open.
