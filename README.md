# MeshAlerts

Collects messages from public services in Trøndelag (police, weather, power, water, transport, emergency alerts) and publishes a short summary on a dedicated Meshtastic channel.

- [ARCHITECTURE.md](ARCHITECTURE.md) — how it works, what is implemented, open decisions
- [sources/](sources/README.md) — one file per data source

## Running

```sh
cp .env.example .env    # set MESHALERTS_CONTACT at least
docker compose up -d --build
docker compose logs -f
```

It starts in **dry-run mode**: it fetches everything and logs what it would send, without transmitting. The first fetch of each source only records what is already there; messages appear when something changes after that.

To transmit, set up a channel on your Meshtastic node yourself, then set `MESHALERTS_NODE_ADDR`, `MESHALERTS_CHANNEL` and `MESHALERTS_DRY_RUN=false` in `.env` and run `docker compose up -d` again. The channel name is case-sensitive. The service only sends text; it never changes the node's configuration.

All settings are described in [.env.example](.env.example).

### Using the published image

Every push to `main` that passes the checks publishes an image for amd64 and arm64:

```sh
docker pull ghcr.io/868-no/meshalerts:latest
```

To run that instead of building locally, set `image: ghcr.io/868-no/meshalerts:latest` in `compose.yaml` and drop `--build`. Version tags (`v1.2.3`) are published as `1.2.3` and `1.2`. While the repository is private, pulling needs `docker login ghcr.io`.

## What gets sent

- **At once:** orange and red warnings, power outages of 1000+ customers, emergency alerts that mention Trøndelag.
- **In a digest every 5 minutes:** yellow warnings, fire, rescue and accident entries from the police log, urgent water shutoffs, outages of 20+ customers, newly closed bus stops.
- **Not at all:** routine police log entries, planned water work, small outages, timetable information.

Messages are at most 200 bytes and at least 30 seconds apart. With `MESHALERTS_AI_URL` set, a single item whose text is too long is shortened by a language model when its answer passes the checks; otherwise the text is cut off at the limit.

## Checking the node

These use the settings in `.env` and need a built binary (`make build`):

```sh
set -a; . ./.env; set +a
bin/meshalerts -channels               # list the node's channels; sends nothing
bin/meshalerts -send "MeshAlerts test" # send one message on the configured channel
```

## Watching it

```sh
docker compose logs -f | grep -E "sent|failed|rejected|dropped"
docker compose ps        # shows healthy when a source has fetched in the last 30 minutes
docker compose down      # stop; state is kept in the data volume
```

## Development

Needs Go and, for the image targets, Docker.

```sh
make lint     # formatting and static analysis, including security checks
make test     # tests with the race detector
make audit    # known vulnerabilities, leaked secrets, module integrity
make image    # lint the Dockerfile, build the image, scan it
make hooks    # run lint before every commit
make proto    # regenerate the Meshtastic protobuf code (needs protoc)
```

The test in `internal/ai` that talks to a real model runs only when the `MESHALERTS_AI_*` settings are in the environment.

## Licences

The Meshtastic protobuf definitions in `third_party/meshtastic` are GPL-3.0. Data from the sources is used under their terms; see each file in `sources/`.
