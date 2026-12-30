# vectorcore-nrf

> [!WARNING]
> **Under development: there is no working program yet.** This page says what is planned.
> See [Status](#status).

The 5G Core Network Repository Function (NRF) of VectorCore, written in Go. Network functions
(NFs) register with the NRF, keep their registration alive with heartbeats, find each other
through it, and are told when another NF comes, changes or goes.

Behaviour is to follow 3GPP Release 17, mainly TS 29.510. Where that would break compatibility
with Open5GS NFs, and only there, Open5GS wins; each such place will be marked `DEVIATION` in the
code and listed here.

## Status

| Part | State |
|---|---|
| NF management (`nnrf-nfm`): register, replace, update, heartbeat, deregister, list, get | Planned, phase 1 |
| Subscriptions and notifications | Planned, phase 1 |
| NF discovery (`nnrf-disc`) | Planned, phase 1 |
| Read-only management API, with an explanation of why an NF was or was not discovered; Prometheus metrics | Planned, phase 1 |
| OAuth2 access tokens (`nnrf-oauth2`) | Planned, phase 2 |
| TLS with client certificates; more discovery parameters | Planned, phase 3 |
| Read-only status page | Optional, last |

Not planned for now: other PLMNs (roaming, hNRF), NRF hierarchy and forwarding, shared data,
stored searches, SCP domain routing, bootstrapping, and state shared between several NRFs.

## Security

Until TLS with client certificates is built, an NF's identity is only what it claims: anyone who
can reach the NRF can register, change or remove an NF. The management API will have no login.
Keep both on trusted networks.

## License

[Apache License 2.0](LICENSE)
