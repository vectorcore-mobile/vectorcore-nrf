# vectorcore-nrf

[![CI](https://github.com/vectorcore-mobile/vectorcore-nrf/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/vectorcore-mobile/vectorcore-nrf/actions/workflows/ci.yml)

> [!WARNING]
> **Under development.** NFs can register, find each other and are told about changes. Tried with an
> Open5GS core, also with user traffic. Access tokens and TLS with client certificates are built. See [Status](#status).

The 5G Core Network Repository Function (NRF) of VectorCore, written in Go. Network functions
(NFs) register with the NRF, keep their registration alive with heartbeats, find each other
through it, and are told when another NF comes, changes or goes.

Behaviour follows 3GPP Release 17, mainly TS 29.510. Where that would break compatibility
with Open5GS NFs, and only there, Open5GS wins; each such place is marked `DEVIATION` in the
code and listed here:

- **A changed or suspended NF (DEV-001, DEV-002).** Open5GS NFs refuse the event `NF_PROFILE_CHANGED`
  with 400. A subscriber that does so gets `NF_REGISTERED` with the new profile instead, or
  `NF_DEREGISTERED` if the NF is suspended. Other subscribers get what the standard says.
- **The list of NF instances (DEV-003).** It leaves out suspended NFs, for every reader. An Open5GS NF
  takes over all NFs in the list when it starts and does not look at their status, so it would use a
  dead one. A suspended NF can still be read by its ID.

These are there for Open5GS only. An NF of VectorCore must not depend on them: it has to accept
`NF_PROFILE_CHANGED` and must not choose an NF whose status is not `REGISTERED`.

## Status

| Part | State |
|---|---|
| HTTP/2 server with limits and timeouts, config file, health, status and metrics | Built |
| NF management (`nnrf-nfm`): register, replace, update, heartbeat, deregister, list, get | Built; tried with Open5GS and vectorcore-hss, see below |
| Subscriptions and notifications, kept over a restart | Built; tried with Open5GS (vectorcore-hss does not subscribe) |
| NF discovery (`nnrf-disc`) | Built; tried with the AMF and AUSF of Open5GS and the AUSF of vectorcore-hss |
| Read-only management API, with an explanation of why an NF was or was not discovered; Prometheus metrics | Built |
| OAuth2 access tokens (`nnrf-oauth2`), off without a key | Built; tried with vectorcore-hss (AUSF and UDM). Open5GS NFs do not use them |
| TLS with client certificates, off without a certificate | Built; tried with a whole core of Open5GS (AMF, SMF, NSSF, SCP) and vectorcore-hss (`0392870`), all with client certificates, direct and through the SCP |
| Discovery parameters for a whole 5GC (BSF, UPF, CHF, HSS, NEF, NWDAF, LMF, SCP, SEPP and others) | Built and unit tested only: no such NF was there to try them with |
| Read-only status page | Optional, last |

Tried with Open5GS 2.8.0 (`157f611`): AMF, SMF, NSSF and SCP, with vectorcore-hss as UDM, UDR, PCF and
AUSF and UERANSIM as gNB and phone. Phones register and get a PDU session, with and without the SCP, also
after the NRF was killed and started again, a profile was changed or an SMF was killed. With the
Open5GS UPF, phones sent and received data through their sessions, new ones also while the NRF was down
and after an SMF was killed. The gNB and phones were simulated, with IPv4 only.

Optional in the standard and not built: compressed answers (compressed requests are taken), answers
with only the changes of a profile, redirects to another NRF. For subscriptions: the conditions
`UPF_COND`, `NWDAF_COND`, `NEF_COND` and `DCCF_COND` (refused with 400), and `profileChanges` and
compressed bodies in notifications.

For discovery: `complex-query` (refused with 400), stored searches, `noProfileMatchInfo`, the priorities
an NRF may set for `preferred-locality`, and 403 for a type of NF a requester may not discover (the
answer is an empty list). Of the query parameters, all of Release 17 are supported but five: `complex-query`; `hnrf-uri`,
`nrf-disc-uri` and `target-nw-resolution`, which need another NRF; and `target-hni`. These, except the first, and unknown ones are
ignored, as the standard asks, and logged once as a warning: the answer can then have NFs that do not fit. That is also so for a
parameter with a type of NF it is not for, such as `supi` for an AMF. A
UDM, UDR, AUSF or PCF that registers with a `groupId` and no ranges is not found by `supi` or `gpsi`: the
NRF does not know who is in the group.

For access tokens: the NRF gives them out, also for its own services (`nnrf-nfm`, `nnrf-disc`), and checks one that comes
with a request to them, but does not insist on one. The client credentials assertion (`3gpp-Sbi-Client-Credentials`) is not checked. The
only signature is ES256. A request for another PLMN with `hnrfAccessTokenUri` is refused.

Not planned for now: other PLMNs (roaming, hNRF), NRF hierarchy and forwarding, shared data,
stored searches, SCP domain routing, bootstrapping, and state shared between several NRFs.

## Build and run

Needs Go 1.26 or newer.

```sh
make build                              # bin/nrf
cp config/nrf.example.yaml nrf.yaml     # then set sbi.listen, sbi.api_root and plmns
bin/nrf -c nrf.yaml                     # -d: log to the console as well as to log.file
```

The [operator manual](docs/manual.md) explains installation, every setting, the management API, the metrics
and what to do when something is wrong. A systemd unit is in [systemd/](systemd/vectorcore-nrf.service). `make test` runs gofmt, vet and the tests with the race
detector; `make fuzz` runs the fuzz tests.

The NFs use `sbi.listen` with HTTP/2, with TLS or without (prior knowledge). The management port has:

| Path | What |
|---|---|
| `/api/v1/health` | 200 while the program runs |
| `/api/v1/status` | Version, start time, and counters of requests, NFs, discoveries and notifications |
| `/api/v1/instances` | The NFs with status, last heartbeat and time left; `type`, `status`, `offset`, `limit` |
| `/api/v1/instances/{id}` | One NF with its whole profile |
| `/api/v1/subscriptions` | Who wants to be told what, what is waiting, the last delivery, and if the Open5GS fallback is in use; `offset`, `limit` |
| `/api/v1/discovery/explain` | Takes the query of a discovery and tells for each NF why it is in the answer or not |
| `/api/v1/token-key` | The public key of the access tokens |
| `/api/v1/events` | What happened to NFs lately |
| `/api/v1/logs` | The last log records |
| `/api/v1/openapi.json` | Description of the management API |
| `/metrics` | Prometheus metrics |

Why does the AMF not find an SMF? Ask as the AMF would, and look at `reason`:

```sh
curl 'http://127.0.0.1:8080/api/v1/discovery/explain?target-nf-type=SMF&requester-nf-type=AMF&service-names=nsmf-pdusession&dnn=internet'
```

`reason` is the first query parameter or profile attribute that did not fit, such as `dnn`, `nfStatus` or
`allowedNfTypes`. There can be more.

## Security

Without TLS client certificates (`sbi.tls`, off in the example) an NF's identity is only what it claims: anyone who
can reach the NRF can register, change or remove an NF, and get an access token as that NF. Tokens let a producer see
what the NRF allows; without TLS they do not prove who asks, and can be read on the way.

With them, an NF can register, change and remove only itself, and get tokens only for itself, as far as its certificate
tells who it is (`sbi.tls.identity`). Open5GS NFs can only show their type. A certificate with the type SCP may
act for every NF. There is no check of revoked certificates (CRL, OCSP), and of TLS 1.2 the suite with DHE that
TS 33.210 §6.2.3 makes mandatory is not there: Go does not have it.

The management API has no login,
and shows all profiles and subscriptions and the logs.
Keep both on trusted networks.

An NF that subscribes chooses the address the NRF sends to. The NRF takes only `http` and `https`
URIs, follows no redirects and does not pass on what comes back, but it can be made to send a POST to
any address it can reach. Let the firewall decide where that is.

Who can read the private key of the access tokens can make tokens for everything. The NRF does not start if other
users can read the file, and never logs or shows the key or a whole token.

The private key for TLS is treated the same.

The state file holds the subscriptions and the profiles of the NFs. Only the user of the NRF can read it.

## License

[Apache License 2.0](LICENSE)
