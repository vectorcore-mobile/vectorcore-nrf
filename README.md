# vectorcore-nrf

[![CI](https://github.com/vectorcore-mobile/vectorcore-nrf/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/vectorcore-mobile/vectorcore-nrf/actions/workflows/ci.yml)

> [!WARNING]
> **Under development: not usable as an NRF yet.** The program starts, but has none of the NRF
> services: it answers every request from an NF with an error. See [Status](#status).

The 5G Core Network Repository Function (NRF) of VectorCore, written in Go. Network functions
(NFs) register with the NRF, keep their registration alive with heartbeats, find each other
through it, and are told when another NF comes, changes or goes.

Behaviour is to follow 3GPP Release 17, mainly TS 29.510. Where that would break compatibility
with Open5GS NFs, and only there, Open5GS wins; each such place will be marked `DEVIATION` in the
code and listed here.

## Status

| Part | State |
|---|---|
| HTTP/2 server with limits and timeouts, config file, health, status and metrics | Built |
| Keeping NF instances, heartbeats and expiry | Built and unit tested; no service uses it yet |
| Reading, checking and patching NF profiles | Built and unit tested; no service uses it yet |
| NF management (`nnrf-nfm`): register, replace, update, heartbeat, deregister, list, get | Planned, phase 1 |
| Subscriptions and notifications | Planned, phase 1 |
| NF discovery (`nnrf-disc`) | Planned, phase 1 |
| Read-only management API, with an explanation of why an NF was or was not discovered; Prometheus metrics | Planned, phase 1 |
| OAuth2 access tokens (`nnrf-oauth2`) | Planned, phase 2 |
| TLS with client certificates; more discovery parameters | Planned, phase 3 |
| Read-only status page | Optional, last |

Not planned for now: other PLMNs (roaming, hNRF), NRF hierarchy and forwarding, shared data,
stored searches, SCP domain routing, bootstrapping, and state shared between several NRFs.

## Build and run

Needs Go 1.26 or newer.

```sh
make build                              # bin/nrf
cp config/nrf.example.yaml nrf.yaml     # then set sbi.listen to an address of this machine
bin/nrf -c nrf.yaml                     # -d: log to the console as well as to log.file
```

Every setting is explained in [config/nrf.example.yaml](config/nrf.example.yaml). A systemd unit is
in [systemd/](systemd/vectorcore-nrf.service). `make test` runs gofmt, vet and the tests with the race
detector; `make fuzz` runs the fuzz tests.

The NFs use `sbi.listen` with HTTP/2 without TLS (prior knowledge). The management port has:

| Path | What |
|---|---|
| `/api/v1/health` | 200 while the program runs |
| `/api/v1/status` | Version, start time, requests and connections |
| `/api/v1/openapi.json` | Description of the management API |
| `/metrics` | Prometheus metrics |

## Security

Until TLS with client certificates is built, an NF's identity is only what it claims: anyone who
can reach the NRF can register, change or remove an NF. The management API has no login.
Keep both on trusted networks.

## License

[Apache License 2.0](LICENSE)
