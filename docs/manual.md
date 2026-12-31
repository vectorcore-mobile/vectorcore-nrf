# VectorCore NRF: operator manual

How to install, set up and watch the NRF, and what to do when something is wrong. What it does and
does not do yet is in the [README](../README.md); the clauses of the standards are in [specs.md](specs.md).

## 1. Before you start

- Linux, and one address that the other NFs can reach. Go 1.26 or newer to build.
- **A trusted network.** There is no TLS yet, and access tokens do not replace it. Anyone who can reach
  `sbi.listen` can register, change or remove an NF, and anyone who can reach `management.listen` can read
  everything. Let only the core's NFs reach the first, and only the operator the second.
- The NRF sends notifications to addresses its subscribers choose. Let the firewall allow only the
  addresses of the NFs.
- One NRF for a network. There is no state shared between several.

## 2. Install

```sh
make build
install -D -m 755 bin/nrf /opt/vectorcore/bin/nrf
install -D -m 644 config/nrf.example.yaml /opt/vectorcore/etc/nrf.yaml
install -m 644 systemd/vectorcore-nrf.service /etc/systemd/system/
```

Then change these in `/opt/vectorcore/etc/nrf.yaml`. The rest can stay as it is.

| Setting | To |
|---|---|
| `sbi.listen` | The address and port of this machine for the other NFs |
| `sbi.api_root` | What the other NFs reach it by, mostly `http://` and the same address and port |
| `nf_management.plmns` | The PLMNs of your network. Open5GS NFs take them over: they must be right |

```sh
systemctl daemon-reload
systemctl enable --now vectorcore-nrf
curl http://127.0.0.1:8080/api/v1/health      # {"status":"ok"} and a link to its schema
```

The unit makes a user of its own without privileges, `/var/lib/vectorcore/nrf` for the state file and
`/var/log/vectorcore/nrf` for a log file.

By hand: `bin/nrf -c nrf.yaml`. `-d` logs to the console as well as to `log.file`, `-v` prints the version. If
the config is wrong the NRF does not start, and names every setting that is wrong.

## 3. Connect the NFs

They speak HTTP/2 without TLS to `sbi.listen`, from the first byte (prior knowledge). HTTP/1.1 is not
answered: with `curl`, use `--http2-prior-knowledge`.

**Open5GS:** in the config of each NF, in place of the NRF of Open5GS, which must not run:

```yaml
smf:
  sbi:
    client:
      nrf:
        - uri: http://192.0.2.10:7777
```

With an Open5GS SCP only the SCP has this, and the others have `scp:` with the address of the SCP. The NSSF
also has the address of the NRF under `nsi`.

**vectorcore-hss:** set the address of the NRF in its config; it registers its UDM, UDR, PCF and AUSF.

Then see who is there:

```sh
curl http://127.0.0.1:8080/api/v1/instances
```

## 4. How it behaves

**An NF that stops.** It has to report every `heartbeat`. If it is later than that and `heartbeat_margin`, it
becomes `SUSPENDED`: it is not found any more, and the NFs that subscribed are told. With the next heartbeat
it is back. After `suspended_removal` it is removed and has to register again. With the example config
that is 20 s until it is suspended and 10 min more until it is removed. An NF that stops in good order
deregisters, and is gone at once.

**A restart of the NRF.** The subscriptions are kept in the state file, but the list of NFs starts
empty: the NFs are told "not found" at their next heartbeat and register again. Until then a discovery does not find
them; NFs that know each other already go on. An NF that is not back after `restart_grace` and one heartbeat is reported as gone.

**A subscriber that does not answer** is tried again until its subscription ends, and holds up nobody else.
Several changes of one NF become one notification with the result.

**Without the state file** the NRF works, but forgets the subscriptions. NFs behind an Open5GS SCP do not
subscribe again after a restart of the NRF, so they would not be told of new or lost NFs. Keep the file.

**For Open5GS** three things differ from the standard: see the [README](../README.md).

## 5. Access tokens

Off until `access_tokens.key_file` is set. NFs that do not ask for tokens notice nothing.

An NF that wants to use a service asks the NRF for a token (`POST /oauth2/token`) and sends it with its
requests. The producer checks it with the **public** key of the NRF, and decides itself if it insists on one.
**Open5GS NFs do not ask for tokens** (`157f611`): a producer that insists on them cannot be used by them.

Make the key and give it to the NRF. The unit runs the NRF as a user of its own, which cannot read files of root, so
systemd hands the key over:

```sh
umask 077
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out /opt/vectorcore/etc/nrf-token.key
systemctl edit vectorcore-nrf        # [Service]
                                     # LoadCredential=nrf-token.key:/opt/vectorcore/etc/nrf-token.key
```

Set `key_file: /run/credentials/vectorcore-nrf.service/nrf-token.key` and restart. Without systemd, `key_file` is the file itself;
it must belong to the user of the NRF, with mode 600.

The public key, for the NFs that check tokens:

```sh
openssl pkey -in /opt/vectorcore/etc/nrf-token.key -pubout -out nrf-token.pub    # or: pem in /api/v1/token-key
```

In vectorcore-hss that is `nrf_public_key_file`, with `oauth2_enabled: true`.

**Who gets a token.** Only a registered NF, and what it tells of itself must be what is in its profile. It gets
a scope if an NF of the type it asks for (or the one NF it names) has the service and allows it:
`allowedNfTypes` and the other `allowed...` rules, as in a discovery, and `allowedOperationsPerNfType` and
`allowedOperationsPerNfInstance`. Without these two, only the name of the service is granted.

**What a token does not do.** Without TLS an NF is only who it claims to be, so anyone who can reach the NRF can
register and then get a token: tokens do not replace a trusted network. A token for a type of NF is good at every NF of that
type, also at one that does not allow the consumer, if another one does. It stays good until it ends, also if the NF is removed.

**A new key.** Give the NFs that check tokens both public keys (vectorcore-hss takes several in one file) and restart
them, then change `key_file` and restart the NRF, and after `access_tokens.validity` take the old key away.

After a restart of the NRF an NF gets no token until it has registered again, with its next heartbeat.

## 6. Settings

Every setting is required: there are no hidden defaults. Unknown settings are errors. Changes are read at
start only. Times are such as `500ms`, `10s`, `5m` or `1h`, more than 0 and at most `24h`. The limits and times
are our own choices, not values from a 3GPP specification, except where a clause is named. The second column is the
value in [nrf.example.yaml](../config/nrf.example.yaml).

### General

| Setting | Example | Meaning |
|---|---|---|
| `log.level` | `info` | `debug`, `info`, `warn` or `error`. `debug` adds a line for each request |
| `log.file` | `""` | Path of a log file (JSON lines), or `""` for standard error (the journal). The NRF does not rotate it and keeps it open: use `copytruncate` with logrotate |
| `log.recent` | `200` | Records kept in memory for `/logs`, 1 to 1000 |
| `nf_instance_id` | `""` | Of this NRF, a UUID version 4. `""`: made once and kept in the state file |
| `state_file` | `/var/lib/vectorcore/nrf/nrf.json` | Subscriptions and what was told, for the time after a restart. The directory must be there and writable. Only one NRF can use it |
| `shutdown_timeout` | `5s` | How long requests in progress may take to finish at a stop |

### `sbi`: the server for the other NFs

| Setting | Example | Meaning |
|---|---|---|
| `sbi.listen` | `192.0.2.10:7777` | Address and port, no host name. IPv6 as `"[2001:db8::10]:7777"` |
| `sbi.api_root` | `http://192.0.2.10:7777` | Start of every URI we give out: scheme and host, no path and no `/` at the end |
| `sbi.max_connections` | `1000` | 1 to 100000. More are closed at once |
| `sbi.max_streams` | `100` | Requests at the same time on one connection, 1 to 10000 |
| `sbi.max_header_bytes` | `65536` | URI and headers of one request, 4096 to 1048576 |
| `sbi.max_body_bytes` | `1048576` | One body, also after decompression, 1024 to 67108864. Larger ones get 413 |
| `sbi.max_all_bodies_bytes` | `67108864` | All bodies at the same time, at least `sbi.max_body_bytes`. More get 503 |
| `sbi.read_timeout` | `10s` | To receive one request |
| `sbi.write_timeout` | `10s` | To answer one request |
| `sbi.idle_timeout` | `5m` | A connection without requests is closed after this |

### `nf_management`: the NFs that register

| Setting | Example | Meaning |
|---|---|---|
| `nf_management.plmns` | `[{mcc: "001", mnc: "01"}]` | The PLMNs of the network, 1 to 100, in quotes. An NF that names none gets these |
| `nf_management.heartbeat` | `10s` | How often an NF must report, whole seconds. Shorter finds dead NFs sooner and makes more traffic |
| `nf_management.heartbeat_min` | `5s` | An NF may propose an interval from this ... |
| `nf_management.heartbeat_max` | `300s` | ... to this. Any other proposal gets `nf_management.heartbeat` |
| `nf_management.heartbeat_margin` | `10s` | An NF this late becomes `SUSPENDED` |
| `nf_management.suspended_removal` | `10m` | And is removed after this. 3GPP has no such rule |
| `nf_management.max_instances` | `1000` | 1 to 100000. More get 500 `INSUFFICIENT_RESOURCES` |
| `nf_management.max_all_profiles_bytes` | `16777216` | All profiles together, as text. In memory an ordinary one takes about 12 times its text, one made to waste space about 50 times |
| `nf_management.max_services` | `100` | In one profile, 1 to 1000 |
| `nf_management.max_patch_operations` | `100` | In one PATCH, 1 to 1000 |
| `nf_management.max_json_depth` | `32` | Objects and arrays inside each other, 10 to 100 |

### `discovery`: the NFs that look for others

| Setting | Example | Meaning |
|---|---|---|
| `discovery.validity` | `30s` | How long an NF may use an answer, whole seconds. Longer saves requests, but an NF can go on using a dead one for as long |

### `subscriptions`: the NFs that want to be told

| Setting | Example | Meaning |
|---|---|---|
| `subscriptions.validity` | `1h` | What an NF gets, and the most it can ask for; at least `1m` |
| `subscriptions.restart_grace` | `60s` | See section 4, restart |
| `subscriptions.load_change` | `10` | Percent points a load must change to be told, 1 to 100 |
| `subscriptions.allow_all` | `false` | Allow subscriptions without a condition, to every NF: much traffic |
| `subscriptions.max` | `10000` | 1 to 1000000. More are refused |
| `subscriptions.max_bytes` | `16384` | Of one subscription, 1024 to 1048576 |
| `subscriptions.notify_timeout` | `5s` | For one notification |
| `subscriptions.retry_max` | `30s` | A subscriber that does not answer is tried again after 1 s, 2 s, 4 s and so on up to this; at least `1s` |
| `subscriptions.ping_interval` | `60s` | Tests a silent connection with a PING; at least 60 s (TS 29.500 §5.2.6) |

### `access_tokens`: OAuth 2.0

See section 5.

| Setting | Example | Meaning |
|---|---|---|
| `access_tokens.key_file` | `""` | The private key that signs the tokens (P-256, PEM), or `""` for no access tokens. The NRF does not start if other users can read the file |
| `access_tokens.validity` | `15m` | Of a token, `1m` to `24h` in whole seconds. A token cannot be called back before that |

### `management`: the server for the operator

| Setting | Example | Meaning |
|---|---|---|
| `management.listen` | `127.0.0.1:8080` | Address and port. There is no login: keep it on this machine or a trusted network |
| `management.recent_events` | `500` | Kept in memory for `/events`, 1 to 10000 |
| `management.read_timeout` | `10s` | To receive one request |
| `management.write_timeout` | `10s` | To answer one request |
| `management.idle_timeout` | `60s` | A connection without requests is closed after this |

## 7. Management API

Read-only, on `management.listen`. The paths start with `/api/v1`, except `/metrics`. Every field is described in
`/api/v1/openapi.json`.

| Path | What |
|---|---|
| `/health` | 200 while the program runs |
| `/status` | Version, start time, and counters of requests, NFs, discoveries, notifications and access tokens |
| `/instances` | The NFs with status, last contact and time left. `type`, `status`, `offset`, `limit` choose |
| `/instances/{id}` | One NF with its whole profile |
| `/subscriptions` | Who wants to be told what, what is waiting (`pending`), the last delivery, and if the Open5GS fallback is in use. `offset`, `limit` |
| `/discovery/explain` | Why a discovery finds an NF or not, see section 9 |
| `/token-key` | The public key of the access tokens; 404 if they are off |
| `/events` | NFs that registered, changed, were suspended, left (`deregistered`) or were removed by the NRF (`removed`) |
| `/logs` | The last log records |

Events and logs are lost at a restart. If they have to stay, use the journal or `log.file`.

## 8. Prometheus metrics

`/metrics` on `management.listen`. Counters start at 0 with the program.

| Metric | What |
|---|---|
| `nrf_build_info` | Always 1, with the `version` |
| `nrf_start_time_seconds` | Start of the program. A change is a restart |
| `nrf_sbi_requests_total` | Requests from NFs |
| `nrf_sbi_connections_open` | Open connections, limited by `sbi.max_connections` |
| `nrf_sbi_connections_refused_total` | Connections over that limit |
| `nrf_nf_instances` | NFs by `type` and `status`. Types that are not in the standard are `other` |
| `nrf_profile_bytes` | All profiles together, limited by `nf_management.max_all_profiles_bytes` |
| `nrf_discoveries_total` | By `result`: `found`, `empty` (no NF fits), `refused` (wrong query) |
| `nrf_subscriptions` | Subscriptions, limited by `subscriptions.max` |
| `nrf_notifications_pending` | Changes that wait to be sent |
| `nrf_notifications_total` | Attempts by `result`: `delivered`, `refused` (not tried again as it is), `failed` (tried again) |
| `nrf_access_tokens_total` | Answers to token requests by `result`: `issued`, `refused` |

Worth an alarm: `nrf_nf_instances{status="SUSPENDED"}` above 0, `nrf_notifications_pending` above 0 for
minutes, any increase of `nrf_sbi_connections_refused_total`, and `nrf_nf_instances` or `nrf_subscriptions` near
their limits. A subscriber that has just lost an NF often looks for another, so some `empty` answers are normal.

## 9. When something is wrong

**An NF does not find another.** Ask as it would, and read `reason`:

```sh
curl 'http://127.0.0.1:8080/api/v1/discovery/explain?target-nf-type=SMF&requester-nf-type=AMF&service-names=nsmf-pdusession&dnn=internet'
```

`reason` is the first query parameter or profile attribute that did not fit; there can be more. `dnn`,
`snssais` or `tai`: compare `smfInfo` at `/instances/{id}` with the query. `nfStatus`: it is suspended.
`allowedNfTypes` and other `allowed...`: it does not want to be found by this NF. `ignored_parameters` are not
supported, so the answer can have NFs that do not fit. Nothing listed: no NF of this type is there
(`other_types` counts the others).

An Open5GS NF often asks nothing: it chooses from the NFs it was told about. If `explain` finds the right one
but the NF does not use it, look at its subscription (`last_delivery`).

| What you see | Why, and what to do |
|---|---|
| `... is in use by another NRF` at the start | Another NRF has this `state_file`. Stop it, or give each its own |
| `state file: ...` with another error | The directory is not there or not writable |
| `sbi: listen ...` or `management: listen ...` | The address is not on this machine, or the port is taken |
| An NF cannot register: 400 | The answer names the attribute (`invalidParams`). Often an instance ID that is not a UUID version 4 |
| 413 | A body, a subscription or the number of services is over its limit |
| 500 `INSUFFICIENT_RESOURCES` | Too many NFs, bytes of profiles, or subscriptions: see their limits |
| `NF status changed` ... `SUSPENDED` | No heartbeat in time: the NF or the network between. If it comes back again and again, raise `nf_management.heartbeat_margin` |
| `NF removed: no heartbeat` | It was suspended for `nf_management.suspended_removal` |
| `NF did not come back after the restart` | It was there before the restart of the NRF and is not now. Its subscribers are told |
| `access_tokens.key_file: ...` at the start | The file is not there, others can read it, or it is no P-256 key |
| `access token refused` | `why` names what did not fit: `nfInstanceId` (not registered), another attribute of the request that differs from the profile, an `allowed...` rule of the producer, `scope` (nobody has the service), `no such NF`. Warned once, then with `log.level: debug` |
| `subscriber not reached, trying again` | The NRF cannot reach the URI: firewall, a wrong address in the NF's config, or the NF is dead |
| `the subscriber refused a notification`, status 400, then `... does not know NF_PROFILE_CHANGED` | Normal with Open5GS: it gets events it knows from now on |
| `a discovery parameter is not supported and ignored` | See `ignored_parameters` above. Logged once for each parameter |
| `patterns in allowedNfDomains cannot be read` | The profile has a regular expression that Go does not know. It allows nobody |
| `the state file is damaged: starting without it` | It was put aside (`kept as`), and the subscriptions are lost. Restart NFs behind an SCP so that they subscribe again |
| `the state file was not written` | Disk full or not writable. The NRF goes on, but a restart now would lose the changes |

For more, set `log.level: debug` and restart: every request is then logged, and `/logs` is full soon.

## 10. Update and backup

Replace the binary and restart: `systemctl restart vectorcore-nrf`. Compare your config with the new example first, as a
new setting is required. Nothing has to be backed up but the config and the key of the access tokens. The state file is only good for the time
right after a restart; it holds all NF profiles and addresses, so treat a copy as confidential.
