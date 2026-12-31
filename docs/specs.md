# Specifications

3GPP release: **Rel-17**. These are the newest Rel-17 versions in the 3GPP archive on 2026-12-30.
Clause numbers in the code refer to them.

| Document | Version | Used for |
|---|---|---|
| TS 29.510 | V17.16.0 | The NRF services: management, discovery, access tokens |
| TS 29.500 | V17.16.0 | HTTP/2, headers, status codes and causes, feature negotiation |
| TS 29.501 | V17.9.0 | URIs, PATCH, subscriptions, links, error bodies, query formats |
| TS 29.571 | V17.13.0 | Common data types |
| TS 23.501 | V17.15.0 | How NFs are chosen (§6.3) |
| TS 23.502 | V17.15.0 | Procedures (§4.17) |
| TS 33.501 | V17.16.0 | Authentication and authorisation (§13) |
| TS 23.003 | V17.11.0 | Identifiers |
| RFC 6901, 6902 | | JSON Pointer, JSON Patch |
| RFC 9110, 9111, 9113 | | HTTP semantics, caching, HTTP/2 |
| RFC 9457 | | Problem details |
| TS 33.210 | V17.2.0 | The signature algorithm (§6.3.3), the TLS profile (§6.2) |
| TS 33.310 | V17.9.0 | The certificates of NFs (§6.1.3c) |
| RFC 9310 | | NF types in certificates |
| RFC 7515, 7518, 7519, 6749 | | JWS, its algorithms, JWT, OAuth2 |

The 3GPP documents cite RFC 7230-7235, 7540 and 7807. RFC 9110-9113 and 9457 replace them.

## Clauses read

**This is what was read, not what is implemented.** Implemented so far: HTTP/2 only (29.500 §5.2.1),
the general errors (29.500 §5.2.7.2), and of Nnrf_NFManagement the resources `nf-instances` and
`nf-instances/{nfInstanceID}`, `subscriptions` and `subscriptions/{subscriptionID}` and the
notifications; of Nnrf_NFDiscovery the resource `nf-instances`; and Nnrf_AccessToken without other NRFs.

- **TS 29.510:** §5.1, §5.2.1, §5.2.2.1 to §5.2.2.5.2, §5.2.2.5.6, §5.2.2.6 to §5.2.2.9, §5.3.1 to
  §5.3.2.2.3; §6.1.1 to §6.1.3.5, §6.1.5, §6.1.6.2.2, .3, .5, .7 to .12, .16, .17, .19, .20, .25,
  .27 to .30, .35 to .43, .107, §6.1.6.3.2, .6, .7, .12, .14, §6.1.7 to §6.1.9; §6.2.1 to §6.2.3.2,
  §6.2.6.2.2 to .4 (parts), .13, §6.2.6.3.3, §6.2.7, §6.2.8, §6.2.9 (part); Annex B
- **TS 29.500:** §5.2.2.2, §5.2.3.2.3, §5.2.3.3.6, §5.2.4 to §5.2.10, §6.2, §6.6.2 to §6.6.4, §6.9
- **TS 29.501:** §4.4, §4.6.1.1.3.2, §4.6.2.2.3.2, §4.6.2.2.4, §4.6.2.3, §4.7.2.1, §4.8.1, §4.8.2,
  §4.9.4, §5.3.13
- **TS 29.571:** §5.2.4.1, §5.4.4.2, §5.4.4.4, §5.4.4.67, §5.4.5.1
- **TS 23.502:** §4.17.1 to §4.17.4
- **TS 33.501:** §13.3.0, §13.3.1
- **RFC 6902:** §4.3, §5

Read for step 2 and before subscriptions and discovery (long paragraphs in part):

- **TS 29.510:** §6.1.6.2.2 to .12 again in full, .59, .65, .71, .99, .102, §6.1.3.3.3.2, .3, Annex B; §6.1.6.2.44, .54, .55, .60, .64, .67 to .70, .83, .100, .101; more of §6.2.9
- **TS 29.500:** §6.6.3; §5.2.1, §5.2.6, §5.3, §6.10.8.2
- **TS 29.571:** §5.2.2, §5.2.4.3, §5.2.4.6, §5.3.2, §5.3.4.1, §5.4.2, §5.4.4.3, §5.4.4.66
- **TS 23.501:** §6.3.1, §6.3.1.0, §6.3.2, §6.3.4, §6.3.5, §6.3.7.1, §6.3.8, §6.3.9; §6.2.6.2 on ranges and groups
- **TS 23.003:** §2.2A, §2.10.1, §9.1, §9.1.1, §9.1.2, §19.4.2.3, §28.4.2, §28.12, §28.13
- **RFC 9113:** §3.3, §3.4
- **RFC 6901:** §3 to §7. **RFC 6902:** §4, §5, appendix A

Read for step 7 (discovery):

- **TS 29.510:** §5.3.2.2.1, .2, §6.2.2.2, §6.2.3.1, §6.2.3.2.1 to §6.2.3.2.3.1 with all parameters and notes,
  §6.2.6.2.2 to .4, .6, .12 to .15, §6.2.6.3.3, §6.2.7 to §6.2.9; again §6.1.6.2.6 to .9, .11, .12, .20, .27 to .30
- **TS 29.500:** §5.2.9, §5.2.10.1, .2, §6.6.2. **TS 29.501:** §5.3.13. **TS 29.571:** §5.2.4.6, §5.4.5.1
- **TS 23.003:** §2.2A, §2.2B, §9.1, §9.1.1, §9.1.2, §9A. **TS 23.501:** §6.2.6.2, §6.3.1.0

Read for step 8 (management API, which 3GPP does not define): TS 29.510 §6.1.6.3.3, the types of NF.

Read for phase 2 (access tokens):

- **TS 29.510:** §5.4, §6.3, §6.1.6.2.3 NOTE 11, §6.1.6.2.102, §6.2.6.2.4 NOTE 11. **TS 29.500:** §5.2.3.2.11, §6.7.3
- **TS 33.501:** §13.3.0 to §13.3.1.3, §13.3.8, §13.4.1, §X.2 (parts). **TS 33.210:** §6.3.3
- **RFC 6749:** §3.2, §3.3, §4.4, §5.1, §5.2. **RFC 7515:** §4.1.1, §4.1.4, §4.1.9, §5.1, §7.1, §10.2. **RFC 7518:** §3.1, §3.4.
  **RFC 7519:** §4.1

Read for phase 3 (TLS):

- **TS 33.501:** §13.1.0, §13.3.1, §13.3.2.1, §13.3.2.2, §13.3.8. **TS 33.210:** §6.2. **TS 33.310:** §6.1.3c.1 to §6.1.3c.4
- **TS 29.500:** §6.7. **TS 29.510:** §5.4.2.2.1. **RFC 9310:** §3, Appendix B. **RFC 6750:** §3

Not read: the rest of TS 33.501 §13 (SEPP, SCP), and the RFCs in full.

## Rules to build

### General

| Rule | Clause |
|---|---|
| A method that no resource of the API has: 501. A method this resource does not have: 405 with `Allow` | 29.500 §5.2.7.2 |
| Wrong or missing data: 400 with `cause` and `invalidParams`. The causes are in table 5.2.7.2-1 | 29.500 §5.2.7.2 |
| Wrong media type: 415; for PATCH also `Accept-Patch`. Body too large: 413 | 29.500 §5.2.7.2 |
| Unknown content encoding: 415 with `Accept-Encoding` | 29.500 §6.9.2.1 |
| Unsupported query parameter: ignored for GET, 400 `INVALID_QUERY_PARAM` for other methods | 29.500 §5.2.9 |
| Errors are `application/problem+json` | 29.501 §4.8.2 |
| Objects in a query are JSON; arrays of simple types are separated by commas that are not percent-encoded | 29.501 §5.3.13 |
| Curly brackets in a query may arrive without percent-encoding | 29.500 §5.2.10.2 |
| An error answer should have a `Server` header with the NF type and our instance ID | 29.500 §6.10.8.2 |
| As a client (notifications): be able to test a connection with PING, at an interval that can be set and is 60 s or more | 29.500 §5.2.6 |

### Management

| Rule | Clause (TS 29.510) |
|---|---|
| Instance ID: UUID version 4 | §5.2.2.2.2 |
| PUT: 201 with `Location` when new, 200 when replaced | §5.2.2.2.2, §5.2.2.3.1 |
| Custom NF types and vendor-specific or unknown attributes are accepted and kept | §5.2.2.2.2 |
| `heartBeatTimer`: the value the NF proposes if acceptable, else ours; always in the answer | §6.1.6.2.2 |
| Without `plmnList`, the PLMNs of the NRF are assumed | §6.1.6.2.2 |
| At least one of `fqdn`, `ipv4Addresses`, `ipv6Addresses`; an FQDN if a service uses `https` | §6.1.6.2.2 NOTE 1, §6.1.6.2.3 NOTE 8 |
| The answer may hold only the changes, if the NF supports that | Annex B |
| PATCH is all or nothing. Unknown instance: 404. Wrong `If-Match`: 412. Changing something that is not there: 409 | §5.2.2.3.1 |
| Heartbeat: PATCH that replaces `nfStatus` with `REGISTERED` or `UNDISCOVERABLE`; `load` may be added. 204, without a new `ETag` if nothing changed | §5.2.2.3.2, §6.1.2.2.4 |
| No heartbeat for a configurable time longer than the interval: `SUSPENDED`, not discoverable, subscribers are told | §5.2.2.3.2 |
| `load` without `loadTimeStamp`: the NRF should set the time | §6.1.6.2.2 |
| List: `application/3gppHal+json`, `_links` with `self` and `item`, and `totalItemCount`. Without results there is no `item`. `limit`, or `page-number` with `page-size`. The `ETag` changes only when instances come or go | §6.1.3.2.3.1, §6.1.6.2.25 |
| `nfServiceList` for requesters with the Service-Map feature, else `nfServices` | §6.1.6.2.2 NOTE 15, §6.1.9 |

### Subscriptions and notifications

| Rule | Clause (TS 29.510) |
|---|---|
| **The subscription ID has no hyphen** (pattern `^(...)?[^-]+$`), so it cannot be a plain UUID | §6.1.6.2.16 |
| The NRF decides `validityTime` and always returns it | §5.2.2.5.2, §6.1.6.2.16 |
| PATCH: 204 if the asked time is accepted, 200 with the subscription if another is set. That should not be later than asked | §5.2.2.5.6, 29.501 §4.6.2.2.3.2 |
| `NfInstanceIdCond` for an instance we do not have: 404 `NF_NOT_FOUND`. Not allowed: 403 `SUBSCRIPTION_NOT_ALLOWED` | §6.1.7.3 |
| Without `subscrCond` it is for all NFs; allow that only under strict rules | §6.1.6.2.16 NOTE 1 |
| Nothing is sent about NFs the subscriber may not use | §5.2.2.5.2 |
| A change of `nfStatus`, also to `SUSPENDED`, is `NF_PROFILE_CHANGED` | §5.2.2.6.2 |
| `NF_PROFILE_CHANGED` has `nfProfile` or `profileChanges`, not both | §6.1.6.2.17 NOTE 1 |
| An NF that starts or stops matching, or being allowed: `NF_PROFILE_CHANGED` with `conditionEvent` `NF_ADDED` (with the full profile) or `NF_REMOVED` | §6.1.6.2.17 NOTE 3 |
| `allowedPlmns`, `allowedSnpns`, `allowedNfTypes`, `allowedNfDomains` and `allowedNssais` are never sent | §6.1.6.2.2, §6.1.6.2.3 |
| `interPlmnFqdn` only to subscribers with the Inter-Plmn-Fqdn feature | §6.1.9 |
| `NfServiceSetCond` with `nfSetId`: all equivalent service instances in that NF set. `ScpDomainCond` without `nfTypeList`: every NF, SCP and SEPP of those domains | §6.1.6.2.55, §6.1.6.2.67 |
| `conditionType` tells the newer conditions apart (`UPF_COND`, `NWDAF_COND`, `NEF_COND`, `DCCF_COND`, `SERVICE_NAME_LIST_COND`, `NF_GROUP_LIST_COND`) | §6.1.6.2.60, .69, .70, .83, .100, .101 |
| `subscriptionContext` is included | §6.1.6.2.17 |
| `monitoredAttributes` or `unmonitoredAttributes`, not both; an array index stands for all elements | §6.1.6.2.43, §6.1.6.2.16 NOTE 5 |
| Notifications about `load` may be limited by a threshold | §6.1.6.2.16 NOTE 3 |
| Header `3gpp-Sbi-Callback: Nnrf_NFManagement_NFStatusNotify` | 29.500 §5.2.3.2.3 |
| A callback URI is absolute, without query, fragment or user part | 29.501 §4.4.3 |

### Discovery

| Rule | Clause (TS 29.510) |
|---|---|
| **Unsupported parameters are ignored**, except `complex-query`: 400 `INVALID_QUERY_PARAM` | §5.3.2.2.2, §6.2.3.2.3.1 |
| All other parameters must match, except the `preferred-...` ones | §6.2.3.2.3.1 |
| `service-names`: an NF with at least one of them, returned with only those services | table 6.2.3.2.3.1-1 |
| `snssais`: SST and SD must both be identical. The answer has only the S-NSSAIs that were asked for | same, NOTE 10 |
| `perPlmnSnssaiList` overrides `sNssais`; a service's own list overrides that of the NF; the `smfInfo` prevails over the profile | §6.1.6.2.2, §6.1.6.2.3, §6.1.6.2.12 NOTE 1 |
| No `smfInfo` and no `smfInfoList`: any DNN, TAI and access type, and the S-NSSAIs of the profile | §6.1.6.2.2 NOTE 12 |
| No `taiList` and no `taiRangeList`: any TAI of the network | §6.1.6.2.11, §6.1.6.2.12 |
| `dnn`: network and operator identifier compared by four rules; `*` in an SMF profile is any DNN | table 6.2.3.2.3.1-1 NOTE 11, §6.1.6.2.30 |
| The parameters about an `xxxInfo` (`internal/profile/infosearch.go`): one entry of a list has to match them all | table 6.2.3.2.3.1-1, §6.1.6.2.2 |
| What an absent list means differs: a BSF without ranges has any address, a P-CSCF none that we know; a SEPP reaches any PLMN, an SCP no other | §6.1.6.2.21, .53, .65, .72 |
| `required-pfcp-features`: also UPFs that do not tell their features | table 6.2.3.2.3.1-1 NOTE 16 |
| An LMF or GMLC for certain clients only is found only with that `client-type` | §6.1.6.2.46, .47 |
| Preferred: first or, where the text says so, only those that fit, if there are any. `preferences-precedence` gives the order | table 6.2.3.2.3.1-1, NOTE 5, 8, 15, 19, 20 |
| `guami`: if its AMF failed or was removed, its backup AMFs are returned | same, NOTE 1, §6.1.6.2.11 |
| UDM, AUSF, PCF without `groupId` and ranges: any SUPI. No `routingIndicators` (UDM, AUSF): any | §6.1.6.2.7, .8, .20 |
| `groupId` without ranges: the NRF must find out which SUPIs these are | same, NOTE 1 |
| The `allowed...` lists of a service prevail over those of the NF. The PLMNs of the profile are always allowed | §6.1.6.2.3 NOTE 5 and `allowedPlmns` |
| DNNs and NF (service) set IDs are compared without regard to case | 23.003 §9.1, §28.12, §28.13 |
| SD `FFFFFF` means "no SD" | 23.003 §28.4.2 |
| For a group ID, the NRF uses its own mapping or asks the UDR (`Nudr_GroupIDmap_Query`) | 23.501 §6.3.1 |
| Not allowed to discover the NF type: 403 | §5.3.2.2.2 |
| No match: 200 with an empty `nfInstances`; `noProfileMatchInfo` may say why | §5.3.2.2.2, §6.2.6.2.2 |
| `validityPeriod` and `Cache-Control: max-age` are the same; `ETag` and `If-None-Match` | §6.2.2.2 |

## How NF profiles are checked

TS 29.500 §5.2.7.2 says a value that does not fit the schema "should" be refused, also in an optional
attribute. We refuse it with 400, the cause of table 5.2.7.2-1 and the place as a JSON Pointer.

- **Checked:** the attributes we use for management and discovery: identity, status, addresses, PLMNs,
  S-NSSAIs, `allowed...`, priority, capacity, load, times, sets, services, default notification
  subscriptions, vendor features, collocated NFs, and of the `xxxInfo` attributes and their lists what a
  discovery can ask for: AMF, SMF, UDM, UDR, AUSF, PCF and those in `infoOf` (`internal/profile/info.go`),
  if the NF has that type (TS 29.510 §6.1.6.2.2 to .15, .19 to .24, .27 to .30, .32, .34, .44 to .53,
  .57 to .59, .61 to .63, .65, .71, .72, .75 to .82, .84 to .89, .91 to .94, .99, .103 to .106).
- **Kept without a check:** every other attribute, known or not. A wrong value there reaches the NFs
  that ask for the profile.
- **Taken although the schema is narrower:** an FQDN without a dot, such as `amf`. A `nfStatus` or
  `nfServiceStatus` we do not know, from a later release: such an NF is not discoverable.
- **Not checked although the text has a rule:** that the S-NSSAIs of a service are a subset of those
  of the profile, and that there is one NF set per PLMN.
- **Where the text is silent we chose:** `dnai-list`: one of the DNAIs is enough. `af-ee-data`: all the events, and one of the AFs and
  applications. No `nsacSaiList` or `upfN6IpAddressList`: any.
- **Text and OpenAPI file differ:** `nsacf-capability` is an object without `content` in the file, so a client may send its members as
  parameters (`supportUeSAC=true`). We take both. Strings such as `rat-type` are JSON there, in quotation marks; we take them without too.
- `null` is not "absent": it is refused in the attributes we check.
- Two members with the same name in one object: 400. Names are unique (29.500 §6.6.3), and there is "no
  standard error handling for duplicates" (RFC 6902 appendix A.13).
- A PATCH that does not fit, such as `replace` of an attribute that is not there: 409 (§5.2.2.3.1). A
  PATCH after which the profile is wrong: 400. A PATCH of `nfInstanceId`: 403
  `MODIFICATION_NOT_ALLOWED`.
- Over one of our limits (size, services): 413, the closest status there is.
- A service in both `nfServiceList` and `nfServices`: the one in `nfServiceList` counts, as
  `nfServices` is deprecated.

## How NF instances are kept

`internal/store`. All clauses are of TS 29.510.

- **Heartbeat interval** (§6.1.6.2.2): the one the NF proposes if it is within our limits, otherwise ours.
- **No heartbeat** (§5.2.2.3.2): after the interval and a margin the status becomes `SUSPENDED`. The
  next successful PATCH or PUT restores the status the NF gave. A PATCH that fails is no sign of life.
- **Removal:** an NF that stays suspended is removed after a time we set. The text has no such rule;
  without it, NFs that are gone would fill the store.
- **`loadTimeStamp`:** set by us if the NF sends none. A load with the same value keeps its time, so
  that a heartbeat does not change the entity tag ("if no attribute is modified", §5.2.2.3.2).
- **Entity tag** (§6.1.2.2.4): a hash of the profile, so the same profile has the same tag. `If-Match`
  uses the strong comparison (RFC 9110 §8.8.3.2, §13.1.1); 412 if it does not match.
- **Full store:** 500 `INSUFFICIENT_RESOURCES` (29.500 table 5.2.7.2-1).

## How the management service answers

`internal/nfm`. All clauses are of TS 29.510 unless another document is named.

- **PUT** always answers with the complete profile. Annex B: the NRF "may" send only the changes.
- **PATCH:** 204 without `ETag` for a heartbeat, 200 with the profile for everything else. A heartbeat
  is a `replace` of `nfStatus` with `REGISTERED` or `UNDISCOVERABLE`, and nothing else but loads and
  their times (§5.2.2.3.2, §6.1.2.2.4).
- A heartbeat with `replace` of `/load` from an NF that registered without a load: 409, as for every
  attribute that is not there (§5.2.2.3.1). Open5GS always registers with a load.
- **`If-Match`** also for PUT and DELETE, as TS 29.500 table 5.2.2.2-1 has it. `If-None-Match` for GET.
- **List:** without NFs that are `SUSPENDED`, although they are registered (§5.2.2.8.1): **DEV-003**, for
  Open5GS NFs, which take over all they find there and do not look at `nfStatus`. One `ETag` for the whole collection, so
  it is the same on all pages (§6.1.3.2.3.1 NOTE 2).
- **GET** gives every profile to everyone, with its `allowed...` attributes: they are only kept out of
  notifications (§6.1.6.2.2). Without TLS client certificates we do not know who asks.
- **OPTIONS** names the features Service-Map and Inter-Plmn-Fqdn.
- **gzip** is taken in requests. Answers are never compressed, although §6.1.2.2.3 says "should":
  Open5GS can send `Accept-Encoding: gzip`, but its client does not decompress (`lib/sbi/client.c`,
  `157f611`, read in code).
- Not built: redirects (307, 308).

## How subscribers are told

`internal/subs`, and `subscription.go` and `access.go` in `internal/profile`. All clauses are of
TS 29.510 unless another document is named.

- **Who may know of an NF** (§5.2.2.5.2): decided by the `allowed...` lists and the `req...` attributes.
  A list of a service prevails over that of the NF (§6.1.6.2.3 NOTE 5). What the subscriber did not
  tell counts as not allowed if there is a list for it. Without `reqPlmnList` it is in our PLMN. An NF
  is visible if it or one of its services is allowed; services that are not are left out.
- **Without `subscrCond`:** 403 unless the config allows it (§6.1.6.2.16 NOTE 1).
- **Validity:** as asked, up to our limit; otherwise the limit.
- **An NF that is there already** when a subscription is made is not notified: the text has events only
  for changes.
- **`NF_PROFILE_CHANGED`** has the whole `nfProfile`. With `NF_REMOVED` it has only the ID, type, status
  and addresses the subscriber knew (§6.1.6.2.17 NOTE 3).
- **`loadTimeStamp`** alone is no change, unless it is in `monitoredAttributes`. A change of nothing but
  loads is told from a step we set (§6.1.6.2.16 NOTE 3); it is measured from what was told last.
- **Several changes** while a subscriber is busy or away become one notification with the result. The
  order between different NFs is kept as far as possible.
- **Delivery:** tried again if there is no answer or the answer is 5xx or 429, until the subscription
  ends. Another error is final. The text has no rule for this.
- **After a restart** the subscriptions are back, and NFs that do not register again in time are
  reported as `NF_DEREGISTERED`. NFs that come back unchanged are not reported. A notification that was
  waiting when the NRF crashed is lost; at a crash the file can be one second old.
- **Refused with 400:** the conditions `UPF_COND`, `NWDAF_COND`, `NEF_COND`, `DCCF_COND`, and
  attributes of two conditions in one (they are "mutually exclusive").

## How discovery answers

`internal/disc`, and `search.go` in `internal/profile`. All clauses are of TS 29.510 unless another
document is named.

- **Found** are NFs and services that are `REGISTERED`, by the `allowed...` rules as for subscribers. An NF
  without a service left is returned only if it is allowed itself and the query asks for no service.
- **S-NSSAI** (table 6.2.3.2.3.1-1 NOTE 10): identical SST and SD. An SD in `sdRanges`, or any SD with
  `wildcardSd`, is one the NF has. The lists in the answer have only what was asked for, but an `smfInfo` stays
  whole: NFs such as those of Open5GS keep the profile and look in it for other slices later.
- **SMF:** one entry of `smfInfo` or `smfInfoList` has to match the TAI, the access type, and in one slice both
  the S-NSSAI and the DNN.
- **UDM, UDR, AUSF, PCF:** one entry of the info has to match all parameters. Without `groupId` and ranges, any
  SUPI of the PLMNs of the NF. Ranges are compared at equal length.
- **AMF by GUAMI** (NOTE 1, §6.1.6.2.11): if its AMF is suspended or expired, the `backupInfoAmfFailure` AMFs;
  if it deregistered, the `backupInfoAmfRemoval` ones. This memory is lost at a restart.
- **Preferences:** `preferred-nf-instances` and `preferred-tai` leave only matching NFs if there are any;
  `preferred-locality` puts them first. `preferredSearch` tells what matched.
- **Order:** preferred locality, priority, load, ID. The text gives the order no meaning, but it decides what
  a limit leaves out; `numNfInstComplete` tells that something was.
- **A requester of another PLMN** gets `interPlmnFqdn` as `fqdn` (§6.2.6.2.3 NOTE 3).
- **Not allowed:** 200 without the NF, not 403, so that the answer does not tell that it exists.
- **Features:** Service-Map and Query-SBIProtoc17-Ext1. More parameters are supported than these name.
- A list in a query can have 100 items. That limit is ours.

## How access tokens are given out

`internal/token`, and `token.go` in `internal/profile`.

- **The consumer** must be registered: a "pre-requisite" (TS 33.501 §13.4.1.1.2). An NF that is not could have a token only if
  the NRF can authenticate it (§13.4.1.1.1), which needs TLS. What it tells of itself must match its profile, otherwise
  `invalid_client` (TS 29.510 §5.4.2.2.1).
- **A scope** is granted if a producer of the type, or the one asked for, has the service, allows the consumer by the
  `allowed...` rules of a discovery (§6.3.5.2.2 NOTE 3), and the scope is allowed (§6.1.6.2.3 NOTE 11). Of several scopes the
  allowed ones are granted, and the answer tells them. None: `invalid_scope`, with the same answer if there is no such NF.
- **The status of an NF** does not count: a token tells who may, not who is there.
- **A token for an NF type** is good at every producer of the type, also at one that does not allow the consumer if another
  does. The audience is the type (TS 33.501 §13.4.1.1.2, 1a); only a token for one NF is narrower.
- **What the request names** of PLMN, SNPN, slices, NSIs and sets is in the claims too, slices and NSIs only as far as a producer has them.
- **`sourceNfInstanceId`** is for a DCCF; both NFs must be allowed (TS 33.501 §X.2 step 8).
- **Signature:** ES256, which "shall be supported" (TS 33.210 §6.3.3). `kid` is ours, the start of the SHA-256 of the public key.
- **400** is always an `AccessTokenErr`; 413, 415 and 503 are `ProblemDetails`.
- **For the NRF itself:** tokens for `nnrf-nfm` and `nnrf-disc` are given out as for any producer. One that comes with a request is
  checked: ours, not expired, for the NRF, with the scope, and of the NF in the certificate (TS 29.500 §6.7.3: "shall validate"). None is
  needed: "the usage of the OAuth 2.0 access token for authorization between the NF and the NRF is optional" (TS 33.501 §13.3.1.3).
  Not given out: the narrower scopes of table 6.1.8-1 (`nnrf-nfm:nf-instances:read`); `nnrf-nfm` is enough for everything.
- **`oauth2Required`** in a discovery is that for the PLMN of the requester, if `perPlmnOauth2ReqList` has it (§6.2.6.2.4 NOTE 11).

## Who an NF is, with TLS

`internal/sbi/tls.go`.

- **What a certificate tells** of NF instance ID and NF type must match the request: "The identities in the end entity
  certificates shall be used for authentication and policy checks" (TS 33.501 §13.1.0). The text has no cause for a mismatch: 403
  without one, and `invalid_client` for a token (TS 29.510 §5.4.2.2.1).
- **What it does not tell:** the ID "should" be there and the type "shall" (TS 33.310 §6.1.3c.3). `sbi.tls.identity` says what is needed.
  Open5GS makes a new ID at every start (`lib/sbi/context.c:68`, `157f611`), so with it the ID can never be there. That is within the text, not a deviation.
- **An NF without an ID in its certificate** cannot change, remove or replace an NF of another type.
- **An SCP** may speak for every NF: hop by hop, the NRF relies on the SCP (TS 33.501 §13.3.1.2). It is known by its NF type.
- **The certificate of the NRF** is offered to the NFs it notifies, and their server certificate must fit the host of the URI.

## Choices where the text leaves room

- **`max-payload-size`** has "Default: 124". The text does not say if that also applies when the
  parameter is absent. We apply it: an answer has at most 124 000 octets unless asked otherwise, and never
  more than 2 000 000, also with `max-payload-size-ext`.
- **Patterns** (`allowedNfDomains`, SUPI and TAC ranges) are ECMA-262 regular expressions. Go's
  `regexp` has no look-around or back-references, but cannot be made to run for very long. A pattern
  it cannot read must never widen access.
- **Which SUPIs belong to a `groupId`** is for the NRF to know (TS 23.501 §6.2.6.2). It needs a
  setting, or these NFs are not returned for a `supi`. We do not return them; there is no such setting yet.

## Where the OpenAPI file differs from the text

- `SubscriptionData.subscriptionId` is `required` and `readOnly` in the file. The text says it is
  absent in the request (§6.1.6.2.16). Do not require it.
