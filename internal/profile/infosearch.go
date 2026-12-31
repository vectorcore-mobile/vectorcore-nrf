package profile

import (
	"maps"
	"net/netip"
	"slices"
	"strings"

	"vectorcore-nrf/internal/jsondoc"
)

// The query parameters about the xxxInfo of an NF, and the preferred ones
// (table 6.2.3.2.3.1-1).

// cond is something one entry of the xxxInfo has to fulfil.
type cond struct {
	name string
	fits test
}

type test func(s *Search, i *Info, p *Profile) bool

// Preference is a parameter whose value is only preferred.
type Preference struct {
	Name string
	// Only: if an NF fits, those that do not are left out. Otherwise they come later.
	Only bool
	// Match and Other are attributes of PreferredSearch (§6.2.6.2.6), or "": if all
	// that are returned fit, or with Other if any does and if any does not.
	Match, Other string
	fits         func(s *Search, p *Profile) bool
}

// Fits tells if an NF is as preferred.
func (s *Search) Fits(x *Preference, p *Profile) bool { return x.fits(s, p) }

// preferences are those we have, the most important first if the query does not tell.
var preferences = []Preference{
	// NOTE 8: if preferred instances match "the NRF shall return the corresponding NF
	// profiles; otherwise [...] a list of candidate NF profiles".
	{Name: "preferred-nf-instances", Only: true},
	// "or the NRF shall return NF profiles not matching the TAI if no NF profile is
	// found matching the TAI".
	{Name: "preferred-tai", Only: true, Match: "preferredTaiMatchInd"},
	{Name: "preferred-pgw-ind", Only: true, Match: "preferredPgwMatchInd"},                 // NOTE 20
	{Name: "vsmf-support-ind", Only: true},                                                 // NOTE 15
	{Name: "ismf-support-ind", Only: true},                                                 // NOTE 15
	{Name: "client-type", Only: true},                                                      // "If no NF profile is found dedicately serving [...]"
	{Name: "preferred-analytics-delays", Only: true, Match: "preferredAnalyticsDelaysInd"}, // "if no NWDAF profile is found matching"
	{Name: "preferred-full-plmn", Only: true, Match: "preferredFullPlmnMatchInd"},          // "if no NF profile serving the full PLMN is found"
	{Name: "preferred-collocated-nf-types", Match: "preferredCollocatedNfTypeInd"},         // NOTE 19: "preferentially"
	{Name: "preferred-vendor-specific-features", Match: "preferredVendorSpecificFeaturesInd"},
	{Name: "preferred-vendor-specific-nf-features"},
	{Name: "preferred-api-versions", Match: "preferredApiVersionsMatchInd", Other: "otherApiVersionsInd"},
	{Name: "preferred-locality", Match: "preferredLocalityMatchInd", Other: "otherLocalityInd"},
}

// rank puts the preferences in the order of preferences-precedence. Then "candidate
// matching the higher precedence preference query parameter should have higher
// priority", so only the first may leave out NFs.
func (s *Search) rank(precedence []string) {
	if precedence == nil {
		return
	}
	at := func(p Preference) int {
		if n := slices.Index(precedence, p.Name); n >= 0 {
			return n
		}
		return len(precedence)
	}
	slices.SortStableFunc(s.Preferences, func(a, b Preference) int { return at(a) - at(b) })
	for i := range s.Preferences {
		s.Preferences[i].Only = s.Preferences[i].Only && i == 0
	}
}

// wants makes a parameter that an entry of the info has to fulfil.
func wants[T any](read func(a at, raw string) T, fits func(s *Search, x T, i *Info, p *Profile) bool, types ...string) param {
	return param{types: types, cond: func(a at, raw string) test {
		x := read(a, raw)
		return func(s *Search, i *Info, p *Profile) bool { return fits(s, x, i, p) }
	}}
}

// prefers makes a parameter with a preference.
func prefers[T any](read func(a at, raw string) T, fits func(s *Search, x T, p *Profile) bool, types ...string) param {
	return param{types: types, pref: func(a at, raw string) func(*Search, *Profile) bool {
		x := read(a, raw)
		return func(s *Search, p *Profile) bool { return fits(s, x, p) }
	}}
}

// The three forms of a value in a query.

func plainly[T any](read reader[T]) func(at, string) T {
	return func(a at, raw string) T { return read(a, decoded(a, raw)) }
}

func commas[T any](read reader[T]) func(at, string) []T {
	return func(a at, raw string) []T {
		var items []any
		for i := range strings.SplitSeq(raw, ",") {
			items = append(items, decoded(a, i))
		}
		return few(a, list(read)(a, items))
	}
}

func asJSON[T any](read reader[T]) func(at, string) T {
	return func(a at, raw string) (out T) {
		v, err := jsondoc.Decode([]byte(decoded(a, raw)), 8)
		if err != nil {
			a.bad("must be JSON")
			return out
		}
		if l, ok := v.([]any); ok {
			few(a, l)
		}
		return read(a, v)
	}
}

// word reads a string that the OpenAPI file has as JSON, with quotation marks. The
// table does not say so: we also take it without.
func word(a at, raw string) string {
	s := decoded(a, raw)
	if strings.HasPrefix(s, `"`) {
		return asJSON(text)(a, raw)
	}
	return text(a, s)
}

func truth(a at, v any) bool {
	if v != "true" && v != "false" {
		a.bad("must be true or false")
	}
	return v == "true"
}

func count(hi int) func(at, string) int {
	return func(a at, raw string) int { return natural(a, raw, hi) }
}

// flag is a parameter for an attribute that is true or false, and false if absent.
func flag(attribute string, types ...string) param {
	return wants(plainly(truth), func(_ *Search, x bool, i *Info, _ *Profile) bool { return i.Flags[attribute] == x }, types...)
}

// capabilities is a parameter with an object of such attributes. Those that are
// true in it are needed.
func capabilities(names ...string) func(at, string) map[string]bool {
	return asJSON(func(a at, v any) map[string]bool {
		if o, ok := readObject(a, v); ok {
			return readFlags(o, names...)
		}
		return nil
	})
}

func hasFlags(_ *Search, x map[string]bool, i *Info, _ *Profile) bool {
	for k, v := range x {
		if v && !i.Flags[k] {
			return false
		}
	}
	return true
}

// everyOne and oneOf compare with a list of an info that means "any" if it is absent.
func everyOne(want, have []string) bool {
	return have == nil || !anyOf(want, func(x string) bool { return !slices.Contains(have, x) })
}

func oneOf(want string, have []string) bool {
	return have == nil || slices.ContainsFunc(have, func(x string) bool { return strings.EqualFold(x, want) })
}

func addressIn(ranges []AddrRange, p netip.Prefix) bool {
	return anyOf(ranges, func(r AddrRange) bool { return r.has(p) })
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

func justDigits(s string) string {
	if strings.Trim(s, "0123456789") != "" {
		return ""
	}
	return s
}

func inRanges(ranges []Range, id, digits string) bool {
	return anyOf(ranges, func(r Range) bool { return r.has(id, digits) })
}

// ofHSS is a parameter with an identity of a user of an HSS (§6.1.6.2.57).
func ofHSS(read reader[string], fits func(id string, i *Info, p *Profile) bool) param {
	return wants(plainly(read), func(_ *Search, x string, i *Info, p *Profile) bool {
		// NOTE 1: without all of these "any [...] managed by the PLMN".
		if i.GroupID == "" && i.IMSIs == nil && i.PrivateIDs == nil && i.PublicIDs == nil && i.MSISDNs == nil {
			return true
		}
		return fits(x, i, p)
	}, "HSS")
}

// supportsVSMF is NOTE 15: those that "explicitly indicated support", or else the
// ones that did not register the attribute.
func supportsVSMF(attribute string) param {
	return param{types: []string{"SMF"},
		cond: func(a at, raw string) test {
			x := plainly(truth)(a, raw)
			return func(_ *Search, i *Info, _ *Profile) bool { v, there := i.Flags[attribute]; return !x || !there || v }
		},
		pref: func(a at, raw string) func(*Search, *Profile) bool {
			x := plainly(truth)(a, raw)
			return func(s *Search, p *Profile) bool {
				return !x || anyOf(p.SMF, func(i SMFInfo) bool { return i.More.Flags[attribute] })
			}
		}}
}

func n3(n int) param {
	return wants(asJSON(readN3), func(_ *Search, x N3, i *Info, _ *Profile) bool {
		h := i.Collocated[n]
		return h != nil && (overlap(x.Addrs, h.Addrs) || x.FQDN != "" && sameName(x.FQDN, h.FQDN))
	}, "UPF")
}

func (p *Profile) combined() bool { // NOTE 2: "with the SmfInfo containing pgwFqdn"
	return anyOf(p.SMF, func(i SMFInfo) bool { return i.More.PGWs != nil })
}

func readFeatureMap(a at, v any) []entry[VendorFeatures] { return entries(readVendorFeatures, 0)(a, v) }

func noText(a at, raw string) string { return decoded(a, raw) }

func init() { maps.Copy(params, infoParams) }

var infoParams = map[string]param{
	// UPF and MB-UPF. What depends on the slice and DNN is compared in matchSlices.
	"pdu-session-types":   {read: array(text, func(s *Search) *[]string { return &s.pduTypes }), types: []string{"UPF"}},
	"ipv4-index":          {read: structured(ipIndex, func(s *Search) *string { return &s.ipv4Index }), types: []string{"UPF"}},
	"ipv6-index":          {read: structured(ipIndex, func(s *Search) *string { return &s.ipv6Index }), types: []string{"UPF"}},
	"redundant-transport": {read: func(s *Search, a at, raw string) { x := plainly(truth)(a, raw); s.redundant = &x }, types: []string{"UPF"}},
	"dnai-list":           {read: array(text, func(s *Search) *[]string { return &s.dnais }), types: []string{"UPF", "SMF", "EASDF", "NEF"}},
	"smf-serving-area":    wants(plainly(text), inServingArea, "UPF"),
	"mbsmf-serving-area":  wants(plainly(text), inServingArea, "MB_UPF"),
	"upf-iwk-eps-ind":     flag("iwkEpsInd", "UPF"),
	"upf-ue-ip-addr-ind":  flag("ueIpAddrInd", "UPF"),
	"redundant-gtpu":      flag("redundantGtpu", "UPF"),
	"ipups":               flag("ipups", "UPF"),
	"data-forwarding":     flag("dataForwarding", "UPF"),
	"atsss-capability":    wants(capabilities("atsssLL", "mptcp", "rttWithoutPmf"), hasFlags, "UPF"),
	"w-agf-info":          n3(0),
	"tngf-info":           n3(1),
	"twif-info":           n3(2),
	"required-pfcp-features": wants(plainly(octets), func(_ *Search, x string, i *Info, _ *Profile) bool {
		return i.PFCP == "" || supports(turned(i.PFCP), turned(x)) // NOTE 16: "may also return" those that do not tell
	}, "UPF", "MB_UPF"),

	// AMF and SMF.
	"high-latency-com": wants(plainly(func(a at, v any) bool {
		if v != "true" { // "Presence of this IE with false value shall be prohibited"
			a.bad("must be true")
		}
		return true
	}), func(_ *Search, _ bool, i *Info, _ *Profile) bool { return i.Flags["highLatencyCom"] }, "AMF"),
	"support-onboarding-capability": wants(plainly(truth), func(_ *Search, x bool, i *Info, _ *Profile) bool {
		// smfOnboardingCapability "is deprecated and replaced by smfUPRPCapability".
		return !x || i.Flags["amfOnboardingCapability"] || i.Flags["smfOnboardingCapability"] || i.Flags["smfUPRPCapability"]
	}, "AMF", "SMF"),
	"pgw-ind": wants(plainly(truth), func(_ *Search, x bool, i *Info, p *Profile) bool {
		return x && i.PGWs != nil || !x && !p.combined()
	}, "SMF"),
	"preferred-pgw-ind": prefers(plainly(truth), func(_ *Search, x bool, p *Profile) bool { return p.combined() == x }, "SMF"),
	"pgw": wants(plainly(fqdn), func(_ *Search, x string, i *Info, _ *Profile) bool {
		return anyOf(i.PGWs, func(y string) bool { return sameName(x, y) })
	}, "SMF"),
	"pgw-ip": wants(asJSON(readIPAddr), func(_ *Search, x IPAddr, i *Info, _ *Profile) bool {
		return anyOf(i.PGWAddrs, func(y IPAddr) bool { return covers(y, x) })
	}, "SMF"),
	"vsmf-support-ind": supportsVSMF("vsmfSupportInd"),
	"ismf-support-ind": supportsVSMF("ismfSupportInd"),

	// BSF and P-CSCF. Without ranges a BSF "can serve any" address; for a P-CSCF the
	// absence "does not mean the P-CSCF can serve any" (§6.1.6.2.21, .53).
	"ue-ipv4-address": wants(plainly(ipv4Whole), func(_ *Search, x netip.Prefix, i *Info, p *Profile) bool {
		return i.IPv4 == nil && p.Type == "BSF" || addressIn(i.IPv4, x)
	}, "BSF", "PCSCF"),
	"ue-ipv6-prefix": wants(plainly(ipv6Prefix), func(_ *Search, x netip.Prefix, i *Info, p *Profile) bool {
		return i.IPv6 == nil && p.Type == "BSF" || addressIn(i.IPv6, x)
	}, "BSF", "PCSCF"),
	"ip-domain": wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool {
		return i.IPDomains == nil || slices.Contains(i.IPDomains, x)
	}, "BSF"),

	// CHF, HSS, UDM, AUSF, UDR, PCF, UDSF.
	"chf-supported-plmn": wants(asJSON(readPLMN), func(_ *Search, x PLMN, i *Info, _ *Profile) bool {
		return i.PLMNRanges == nil || anyOf(i.PLMNRanges, func(r Range) bool { return r.hasPLMN(x.MCC + x.MNC) })
	}, "CHF"),
	"imsi": ofHSS(number15, func(x string, i *Info, _ *Profile) bool { return inRanges(i.IMSIs, x, x) }),
	"ims-private-identity": ofHSS(text, func(x string, i *Info, _ *Profile) bool {
		if i.PrivateIDs == nil { // NOTE 2: if they "are derived from their IMSIs [...] only register imsiRanges"
			x, _, _ = strings.Cut(x, "@")
			return justDigits(x) != "" && inRanges(i.IMSIs, x, x)
		}
		return inRanges(i.PrivateIDs, x, justDigits(x))
	}),
	"ims-public-identity": ofHSS(text, func(x string, i *Info, _ *Profile) bool { return inRanges(i.PublicIDs, x, justDigits(x)) }),
	"msisdn":              ofHSS(text, func(x string, i *Info, _ *Profile) bool { return inRanges(i.MSISDNs, x, justDigits(x)) }),
	"internal-group-identity": wants(plainly(groupID), func(_ *Search, x string, i *Info, p *Profile) bool {
		// Without ranges a TSCTSF "can serve any"; for the others "it does not imply that
		// [it] supports all internal groups" (§6.1.6.2.7, .91, .104).
		return i.InternalGroups == nil && p.Type == "TSCTSF" || inRanges(i.InternalGroups, x, strings.ToLower(x))
	}, "UDM", "NSSAAF", "TSCTSF"),
	"home-pub-key-id": wants(count(255), func(s *Search, x int, i *Info, _ *Profile) bool {
		return i.SUCI == nil || anyOf(i.SUCI, func(y SUCIInfo) bool { // "all attributes of at least one entry"
			return (y.Keys == nil || slices.Contains(y.Keys, x)) && (y.Routing == nil || s.routing == "" || slices.Contains(y.Routing, s.routing))
		})
	}, "AUSF", "UDM"),
	"shared-data-id": wants(plainly(text), func(_ *Search, x string, i *Info, p *Profile) bool {
		return anyOf(i.SharedData, func(y Pattern) bool { return y.Match(x) }) ||
			i.SharedData == nil && !anyOf(p.UDR, func(u UserInfo) bool { return !u.none() }) // §6.1.6.2.6 NOTE 1
	}, "UDR"),
	"v2x-support-ind":   flag("v2xSupportInd", "PCF"),
	"prose-support-ind": flag("proseSupportInd", "PCF"),
	"v2x-capability":    wants(capabilities(v2xFlags...), hasFlags, "PCF"),
	"prose-capability":  wants(capabilities(proseFlags...), hasFlags, "PCF"),
	"realm-id": wants(plainly(text), func(s *Search, x string, i *Info, _ *Profile) bool {
		ranges, there := i.Storage[x]
		return i.Storage == nil || // "determined by the UDSF's consumer by other means"
			there && (s.storage == "" || inRanges(ranges, s.storage, justDigits(s.storage)))
	}, "UDSF"),
	"storage-id": {read: scalar(text, func(s *Search) *string { return &s.storage }), types: []string{"UDSF"}},

	// NEF. The text does not say if one or every event is meant: we want them all, as
	// for an NWDAF.
	"nef-id": wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool { return i.NEFID == x }, "NEF"),
	"pfd-data": wants(asJSON(readPFD), func(_ *Search, x PFDData, i *Info, _ *Profile) bool {
		return i.PFD == nil || overlap(x.Apps, i.PFD.Apps) || overlap(x.AFs, i.PFD.AFs) // "at least one of"
	}, "NEF"),
	"af-ee-data": wants(asJSON(readAFEvents), func(_ *Search, x AFEvents, i *Info, _ *Profile) bool {
		h := i.AFEvents
		return h != nil && everyOne(x.Events, h.Events) && (x.AFs == nil || h.AFs == nil || overlap(x.AFs, h.AFs)) &&
			(x.Apps == nil || h.Apps == nil || overlap(x.Apps, h.Apps))
	}, "NEF"),
	"uas-nf-functionality-ind": flag("uasNfFunctionalityInd", "NEF"),
	"tai-list": wants(asJSON(list(readTAI)), func(_ *Search, x []TAI, i *Info, p *Profile) bool {
		return !anyOf(x, func(t TAI) bool { return !i.Area.has(&t, p) }) // "all the TAIs in the list"
	}, "NEF"),

	// NWDAF, DCCF, MFAF.
	"event-id-list":               wants(commas(text), func(_ *Search, x []string, i *Info, _ *Profile) bool { return everyOne(x, i.EventIDs) }, "NWDAF"),
	"nwdaf-event-list":            wants(commas(text), func(_ *Search, x []string, i *Info, _ *Profile) bool { return everyOne(x, i.NWDAFEvents) }, "NWDAF"),
	"analytics-aggregation-ind":   flag("analyticsAggregation", "NWDAF"),
	"analytics-metadata-prov-ind": flag("analyticsMetadataProvisioning", "NWDAF"),
	"serving-nf-type":             wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool { return oneOf(x, i.ServingTypes) }, "DCCF", "NWDAF", "MFAF"),
	"serving-nf-set-id":           wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool { return oneOf(x, i.ServingSets) }, "DCCF", "NWDAF", "MFAF"),
	"ml-analytics-info-list": wants(asJSON(list(readML)), func(_ *Search, x []MLInfo, i *Info, _ *Profile) bool {
		return anyOf(x, func(w MLInfo) bool { // "at least one of the MlAnalyticsInfo in this list"
			return anyOf(i.ML, func(h MLInfo) bool {
				return everyOne(w.IDs, h.IDs) && (w.SNSSAIs == nil || h.SNSSAIs == nil || hasAny(h.SNSSAIs, w.SNSSAIs)) &&
					(w.TAIs == nil || h.TAIs == nil || overlap(w.TAIs, h.TAIs))
			})
		})
	}, "NWDAF"),
	"preferred-analytics-delays": prefers(asJSON(entries(integer(0, 1<<31-1), 0)), func(_ *Search, x []entry[int], p *Profile) bool {
		return anyOf(p.Infos, func(i Info) bool {
			return i.Delay != nil && !anyOf(x, func(e entry[int]) bool {
				return *i.Delay > e.value || !oneOf(e.key, i.EventIDs) && !oneOf(e.key, i.NWDAFEvents)
			})
		})
	}, "NWDAF"),

	// LMF and GMLC.
	"lmf-id":       wants(word, func(_ *Search, x string, i *Info, _ *Profile) bool { return i.LMFID == x }, "LMF"),
	"an-node-type": wants(word, func(_ *Search, x string, i *Info, _ *Profile) bool { return oneOf(x, i.ANTypes) }, "LMF"),
	"rat-type":     wants(word, func(_ *Search, x string, i *Info, _ *Profile) bool { return oneOf(x, i.RATTypes) }, "LMF"),
	"gmlc-number":  wants(plainly(number15), func(_ *Search, x string, i *Info, _ *Profile) bool { return slices.Contains(i.GMLCNumbers, x) }, "GMLC"),
	"client-type": {types: []string{"LMF", "GMLC"},
		cond: func(a at, raw string) test {
			x := word(a, raw)
			return func(_ *Search, i *Info, _ *Profile) bool { return oneOf(x, i.ClientTypes) }
		},
		pref: func(a at, raw string) func(*Search, *Profile) bool {
			x := word(a, raw)
			return func(_ *Search, p *Profile) bool {
				return anyOf(p.Infos, func(i Info) bool { return slices.Contains(i.ClientTypes, x) })
			}
		}},

	// NSACF and EASDF. The text does not say what the absence of nsacSaiList and of
	// upfN6IpAddressList means: we take it as "any", as for the other lists.
	"nsacf-capability": wants(capabilities("supportUeSAC", "supportPduSAC"), hasFlags, "NSACF"),
	// The OpenAPI file has nsacf-capability as an object without "content", and that
	// is one parameter for each member.
	"supportUeSAC":  wants(plainly(truth), func(_ *Search, x bool, i *Info, _ *Profile) bool { return !x || i.Flags["supportUeSAC"] }, "NSACF"),
	"supportPduSAC": wants(plainly(truth), func(_ *Search, x bool, i *Info, _ *Profile) bool { return !x || i.Flags["supportPduSAC"] }, "NSACF"),
	"nsac-sai": wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool {
		return i.NSACAreas == nil || slices.Contains(i.NSACAreas, x) || slices.Contains(i.NSACAreas, "ENTIRE_PLMN") // TS 29.571 §5.4.2
	}, "NSACF"),
	"upf-n6-ip": wants(asJSON(readIPAddr), func(_ *Search, x IPAddr, i *Info, _ *Profile) bool {
		return i.UPFAddrs == nil || anyOf(i.UPFAddrs, func(y IPAddr) bool { return covers(y, x) })
	}, "EASDF"),

	// SCP and SEPP (§6.1.6.2.65, .72).
	"address-domain": wants(plainly(fqdn), func(_ *Search, x string, i *Info, _ *Profile) bool {
		return i.Domains == nil || anyOf(i.Domains, func(d Pattern) bool { return d.Match(x) })
	}, "SCP"),
	"ipv4-addr": wants(plainly(ipv4Whole), func(_ *Search, x netip.Prefix, i *Info, _ *Profile) bool {
		return i.Reach != "IPV6" && (i.IPv4 == nil || addressIn(i.IPv4, x))
	}, "SCP"),
	"ipv6-prefix": wants(plainly(ipv6Prefix), func(_ *Search, x netip.Prefix, i *Info, _ *Profile) bool {
		return i.Reach != "IPV4" && (i.IPv6 == nil || addressIn(i.IPv6, x))
	}, "SCP"),
	"served-nf-set-id": wants(plainly(text), func(_ *Search, x string, i *Info, _ *Profile) bool { return oneOf(x, i.ServedSets) }, "SCP"),
	"remote-plmn-id": wants(asJSON(readPLMN), func(_ *Search, x PLMN, i *Info, p *Profile) bool {
		// The absence is "any PLMN" for a SEPP and "no remote PLMN" for an SCP.
		return i.RemotePLMNs == nil && p.Type == "SEPP" || slices.Contains(i.RemotePLMNs, x)
	}, "SCP", "SEPP"),
	"remote-snpn-id": wants(asJSON(readSNPN), func(_ *Search, x PLMN, i *Info, _ *Profile) bool { return slices.Contains(i.RemoteSNPNs, x) }, "SCP", "SEPP"),

	// MB-SMF.
	"mbs-session-id-list": wants(asJSON(list(readSessionID)), servesSession, "MB_SMF"),
	"area-session-id":     {read: func(s *Search, a at, raw string) { x := natural(a, raw, 65535); s.areaSession = &x }, types: []string{"MB_SMF"}},

	// Every NF type.
	"notification-type": wants(plainly(text), func(s *Search, x string, _ *Info, p *Profile) bool {
		fits := func(d DefaultSubscription) bool {
			return d.Type == x && (s.n1Class == "" || d.N1 == s.n1Class) && (s.n2Class == "" || d.N2 == s.n2Class)
		}
		return anyOf(p.Subscriptions, fits) || anyOf(p.Services, func(y Service) bool { return anyOf(y.Subscriptions, fits) })
	}),
	"n1-msg-class":  {read: scalar(text, func(s *Search) *string { return &s.n1Class })},
	"n2-info-class": {read: scalar(text, func(s *Search) *string { return &s.n2Class })},

	"preferred-nf-instances": prefers(commas(uuid4), func(_ *Search, x []string, p *Profile) bool {
		return anyOf(x, func(id string) bool { return strings.EqualFold(id, p.ID) })
	}),
	"preferred-locality": prefers(plainly(text), func(_ *Search, x string, p *Profile) bool { return p.Locality == x }),
	"preferred-tai":      prefers(asJSON(readTAI), func(s *Search, x TAI, p *Profile) bool { return s.matchInfo(p, &x) == "" }, "AMF", "SMF", "UPF"),
	"preferred-full-plmn": prefers(plainly(truth), func(_ *Search, x bool, p *Profile) bool {
		any := func(a Area) bool { return a.TAIs == nil && a.TAIRanges == nil }
		return !x || len(p.AMF)+len(p.SMF)+len(p.Infos) == 0 || anyOf(p.AMF, func(i AMFInfo) bool { return any(i.Area) }) ||
			anyOf(p.SMF, func(i SMFInfo) bool { return any(i.Area) }) || anyOf(p.Infos, func(i Info) bool { return any(i.Area) })
	}),
	"preferred-collocated-nf-types": prefers(commas(text), func(_ *Search, x []string, p *Profile) bool { return overlap(x, p.CollocatedTypes) }),
	"preferred-api-versions": prefers(asJSON(entries(text, 0)), func(_ *Search, x []entry[string], p *Profile) bool {
		return !anyOf(x, func(e entry[string]) bool {
			return !anyOf(p.Services, func(y Service) bool {
				return y.Name == e.key && anyOf(y.FullVersions, func(v string) bool { return matchVersion(e.value, v) })
			})
		})
	}),
	"preferred-vendor-specific-features": prefers(asJSON(readFeatureMap), func(_ *Search, x []entry[VendorFeatures], p *Profile) bool {
		return !anyOf(x, func(e entry[VendorFeatures]) bool {
			return !anyOf(p.Services, func(y Service) bool { return y.Name == e.key && y.VendorFeatures.all(e.value) })
		})
	}),
	"preferred-vendor-specific-nf-features": prefers(asJSON(readVendorFeatures), func(_ *Search, x VendorFeatures, p *Profile) bool { return p.VendorFeatures.all(x) }),
	"preferences-precedence":                {read: array(text, func(s *Search) *[]string { return &s.precedence })},
}

var (
	v2xFlags   = []string{"lteV2x", "nrV2x"}
	proseFlags = []string{"proseDirectDiscovey", "proseDirectCommunication", "proseL2UetoNetworkRelay", "proseL3UetoNetworkRelay", "proseL2RemoteUe", "proseL3RemoteUe"}
)

func inServingArea(_ *Search, x string, i *Info, _ *Profile) bool {
	return i.ServingAreas == nil || slices.Contains(i.ServingAreas, x)
}

func covers(have, want netip.Prefix) bool {
	return have.IsValid() && want.IsValid() && have.Bits() <= want.Bits() && have.Contains(want.Addr())
}

// turned puts the first octet last, as in supports the lowest bits are at the end.
func turned(s string) string {
	b := make([]byte, 0, len(s))
	for i := len(s) - 2; i >= 0; i -= 2 {
		b = append(b, s[i], s[i+1])
	}
	return string(b)
}

// hasPLMN: "12300" to "123999" is every MNC of 123, so that the two can differ in
// length (§6.1.6.2.34, example 1).
func (r Range) hasPLMN(x string) bool {
	if r.Pattern != nil {
		return r.Pattern.Match(x)
	}
	return r.Start <= x && x <= r.End && (len(r.Start) != len(r.End) || len(x) == len(r.Start))
}

// servesSession is mbs-session-id-list: an MB-SMF is returned if it supports one of
// the sessions.
func servesSession(s *Search, x []SessionID, i *Info, p *Profile) bool {
	return anyOf(x, func(w SessionID) bool {
		if w.Service != "" && s.areaSession == nil && i.Area.has(s.tai, p) && anyOf(i.TMGIs, func(r TMGIRange) bool {
			return r.PLMN == w.PLMN && r.Start <= w.Service && w.Service <= r.End
		}) {
			return true
		}
		return anyOf(i.Sessions, func(h Session) bool {
			same := w.Service != "" && w.Service == h.ID.Service && w.PLMN == h.ID.PLMN ||
				w.Source.IsValid() && w.Source == h.ID.Source && w.Destination == h.ID.Destination
			if !same {
				return false
			}
			for id, tais := range h.Areas {
				if (s.areaSession == nil || id == itoa(*s.areaSession)) && (s.tai == nil || slices.Contains(tais, *s.tai)) {
					return true
				}
			}
			return h.Areas == nil && s.areaSession == nil
		})
	})
}

// unfit returns the first parameter that an entry does not fulfil.
func (s *Search) unfit(i *Info, p *Profile) string {
	for _, c := range s.conds {
		if !c.fits(s, i, p) {
			return c.name
		}
	}
	return ""
}

func (s *Search) asks(names ...string) bool {
	return anyOf(s.conds, func(c cond) bool { return slices.Contains(names, c.name) })
}

// matchEntry compares with one entry of the info.
func (s *Search) matchEntry(p *Profile, i *Info, tai *TAI) (why string) {
	// For a session it is the area of the session that counts: servesSession.
	if !(p.Type == "MB_SMF" && s.asks("mbs-session-id-list")) && !i.Area.has(tai, p) {
		return "tai"
	}
	// §6.1.6.2.21, .32, .91: without a group and ranges "any SUPI or GPSI managed by
	// the PLMN". A UDSF "can serve any SUPI range" without them; for an NSSAAF there is
	// no word, and we take it as "managed by the PLMN".
	none := i.GroupID == "" && i.SUPIs == nil && i.GPSIs == nil || i.SUPIs == nil && (p.Type == "UDSF" || p.Type == "NSSAAF")
	imsi, msisdn := numberOf(s.supi, "imsi-"), numberOf(s.gpsi, "msisdn-")
	switch {
	case s.supi != "" && !(none && (p.Type == "UDSF" || managed(imsi, p))) && !inRanges(i.SUPIs, s.supi, imsi):
		return "supi"
	case s.gpsi != "" && !none && !inRanges(i.GPSIs, s.gpsi, msisdn):
		return "gpsi"
	// An HSS without them "does not serve any external groups", a TSCTSF "any".
	case s.group != "" && !(i.ExternalGroups == nil && p.Type == "TSCTSF") && !inRanges(i.ExternalGroups, s.group, ""):
		return "external-group-identity"
	case i.Slices == nil && s.snssais != nil && !s.serves(p.SNSSAIs, p.PerPLMN):
		return "snssais"
	case i.Slices == nil && s.dnn != "" && i.DNNs != nil && !anyOf(i.DNNs, func(d string) bool { return matchDNN(s.dnn, d, p) }):
		return "dnn"
	case i.Slices == nil && !servesDNAI(s.dnais, i.DNAIs):
		return "dnai-list"
	case i.Slices == nil && s.redundant != nil && *s.redundant:
		return "redundant-transport"
	case i.Slices == nil && s.ipv4Index != "":
		return "ipv4-index"
	case i.Slices == nil && s.ipv6Index != "":
		return "ipv6-index"
	// "The NRF should only include this LMF instance to NF discovery with
	// "client-type"" (§6.1.6.2.46, .47). Not if the query names the very NF.
	case i.ClientTypes != nil && s.id == "" && !s.asks("client-type", "lmf-id", "gmlc-number"):
		return "client-type"
	}
	if i.Slices != nil {
		if why = s.matchSlices(i.Slices, i.PDUTypes, p); why != "" {
			return why
		}
	}
	return s.unfit(i, p)
}

// servesDNAI: one of those in the query is enough. The text does not say so, but a
// consumer has a list of DNAIs to choose from (TS 23.501 §5.6.7.1). Without a list
// any can be served, or for an SMF it "does not mean that the SMF [...] does not
// support any DNAI".
func servesDNAI(want, have []string) bool {
	return want == nil || have == nil || slices.Contains(have, "*") || overlap(want, have)
}

// matchSlices: the DNN and all that belongs to it have to be "in the network
// slice(s)" of the query. pduTypes are those of the NF, for a DNN without its own.
func (s *Search) matchSlices(list []Slice, pduTypes []string, p *Profile) (why string) {
	why = "snssais"
	for _, x := range list {
		if s.snssais != nil && !anyOf(s.snssais, x.SNSSAI.has) {
			continue
		}
		if s.redundant != nil && *s.redundant != x.Redundant {
			why = "redundant-transport"
			continue
		}
		for _, d := range x.DNNs {
			types := d.PDUTypes
			if types == nil {
				types = pduTypes
			}
			switch {
			case s.dnn != "" && d.Name != "*" && !matchDNN(s.dnn, d.Name, p):
				if why == "snssais" {
					why = "dnn"
				}
			case !servesDNAI(s.dnais, d.DNAIs):
				why = "dnai-list"
			case !everyOne(s.pduTypes, types):
				why = "pdu-session-types"
			case s.ipv4Index != "" && !slices.Contains(d.IPv4Indexes, s.ipv4Index):
				why = "ipv4-index"
			case s.ipv6Index != "" && !slices.Contains(d.IPv6Indexes, s.ipv6Index):
				why = "ipv6-index"
			default:
				return ""
			}
		}
	}
	return why
}

// numberOf returns the digits behind a prefix such as "imsi-", or "".
func numberOf(id, prefix string) string {
	n, ok := strings.CutPrefix(id, prefix)
	if !ok {
		return ""
	}
	return n
}
