package profile

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Info is one entry of the xxxInfo of an NF type (§6.1.6.2.6 to .109). It has the
// attributes that a discovery asks for, of all types together: the same attribute
// has the same meaning in each, and those a type does not have are empty. For the
// AMF, SMF, UDM, UDR, AUSF and PCF it has only what their own types do not.
type Info struct {
	GroupID                               string
	SUPIs, GPSIs, ExternalGroups          []Range
	InternalGroups                        []Range
	IMSIs, PrivateIDs, PublicIDs, MSISDNs []Range
	PLMNRanges                            []Range
	SharedData                            []Pattern
	SUCI                                  []SUCIInfo
	Area                                  Area
	Slices                                []Slice
	DNNs, DNAIs                           []string
	IPv4, IPv6                            []AddrRange // of phones, or behind an SCP
	IPDomains                             []string
	ServingAreas                          []string // of SMFs or MB-SMFs
	PDUTypes                              []string
	PFCP                                  string
	Collocated                            [3]*N3 // W-AGF, TNGF, TWIF
	PGWs                                  []string
	PGWAddrs                              []IPAddr
	ClientTypes, ANTypes, RATTypes        []string
	LMFID, NEFID                          string
	GMLCNumbers                           []string
	PFD                                   *PFDData
	AFEvents                              *AFEvents
	EventIDs, NWDAFEvents                 []string
	Delay                                 *int
	ServingTypes, ServingSets             []string
	ML                                    []MLInfo
	NSACAreas                             []string
	UPFAddrs                              []IPAddr
	Storage                               map[string][]Range // by realm
	Domains                               []Pattern
	Reach                                 string
	ServedSets                            []string
	RemotePLMNs, RemoteSNPNs              []PLMN
	TMGIs                                 []TMGIRange
	Sessions                              []Session
	Flags                                 map[string]bool // the attributes that are true or false
}

// SUCIInfo is §6.1.6.2.71.
type SUCIInfo struct {
	Routing []string
	Keys    []int
}

// Slice is an S-NSSAI and what an NF has in it for each DNN (§6.1.6.2.14, .15,
// .29, .30, .78, .79, .88, .89, .92, .93).
type Slice struct {
	SNSSAI    SNSSAI
	DNNs      []DNN
	Redundant bool
}

// DNN has the name "*" for every DNN.
type DNN struct {
	Name                     string
	DNAIs, PDUTypes          []string
	IPv4Indexes, IPv6Indexes []string
}

// AddrRange is from From to To, both included.
type AddrRange struct{ From, To netip.Addr }

func (r AddrRange) has(p netip.Prefix) bool {
	return r.From.Compare(p.Masked().Addr()) <= 0 && last(p).Compare(r.To) <= 0
}

// IPAddr is an IpAddr (TS 29.571 §5.4.4.71): one address is a prefix of its length.
type IPAddr = netip.Prefix

// N3 are the N3 terminations of a W-AGF, TNGF or TWIF (§6.1.6.2.51, .52, .61).
type N3 struct {
	Addrs []netip.Addr
	FQDN  string
}

// PFDData is §6.1.6.2.49.
type PFDData struct{ Apps, AFs []string }

// AFEvents is §6.1.6.2.50.
type AFEvents struct{ Events, AFs, Apps []string }

// MLInfo is §6.1.6.2.84.
type MLInfo struct {
	IDs     []string
	SNSSAIs []SNSSAI
	TAIs    []TAI
}

// TMGIRange is §6.1.6.2.86, with the IDs in lower case.
type TMGIRange struct {
	PLMN       PLMN
	Start, End string
}

// SessionID is an MbsSessionId (TS 29.571 §5.9.4.1): a TMGI, an SSM or both.
type SessionID struct {
	PLMN                PLMN
	Service             string // in lower case; "" without a TMGI
	Source, Destination IPAddr
}

// Session is an MbsSession (§6.1.6.2.87).
type Session struct {
	ID    SessionID
	Areas map[string][]TAI // by areaSessionId; nil is without areas
}

func last(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

func whole(a netip.Addr) netip.Prefix { return netip.PrefixFrom(a, a.BitLen()) }

func ipv6Prefix(a at, v any) netip.Prefix {
	s, _ := v.(string)
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is6() || strings.Contains(s, ".") {
		a.bad("must be an IPv6 prefix")
		return netip.Prefix{}
	}
	return p
}

func readIPAddr(a at, v any) (p IPAddr) {
	o, ok := readObject(a, v)
	if !ok {
		return p
	}
	n := 0
	if x := present(o, "ipv4Addr", ipv4); x != nil && x.IsValid() {
		p, n = whole(*x), n+1
	}
	if x := present(o, "ipv6Addr", ipv6); x != nil && x.IsValid() {
		p, n = whole(*x), n+1
	}
	if x := present(o, "ipv6Prefix", ipv6Prefix); x != nil {
		p, n = *x, n+1
	}
	if n != 1 {
		a.bad("needs one of ipv4Addr, ipv6Addr and ipv6Prefix")
	}
	return p
}

// readAddrs reads an Ipv4AddressRange or Ipv6PrefixRange (§6.1.6.2.22, .23): of
// prefixes "the entire IPv6 addresses represented by" both.
func readAddrs(read reader[netip.Prefix]) reader[AddrRange] {
	return func(a at, v any) (r AddrRange) {
		if o, ok := readObject(a, v); ok {
			start, end := required(o, "start", read), required(o, "end", read)
			if start.IsValid() && end.IsValid() {
				if r = (AddrRange{start.Masked().Addr(), last(end)}); r.To.Less(r.From) {
					a.bad("ends before it starts")
				}
			}
		}
		return r
	}
}

func ipv4Whole(a at, v any) (p netip.Prefix) {
	if x := ipv4(a, v); x.IsValid() {
		p = whole(x)
	}
	return p
}

func ipv6Whole(a at, v any) (p netip.Prefix) {
	if x := ipv6(a, v); x.IsValid() {
		p = whole(x)
	}
	return p
}

func single(read reader[netip.Prefix]) reader[AddrRange] {
	return func(a at, v any) (r AddrRange) {
		if p := read(a, v); p.IsValid() {
			r = AddrRange{p.Masked().Addr(), last(p)}
		}
		return r
	}
}

// ipIndex is a number or a string (IpIndex of TS 29.503).
func ipIndex(a at, v any) string {
	switch x := v.(type) {
	case json.Number:
		return string(x)
	case string:
		return x
	}
	a.bad("must be an integer or a string")
	return ""
}

func readN3(a at, v any) (n N3) {
	if o, ok := readObject(a, v); ok {
		n.Addrs = append(optional(o, "ipv4EndpointAddresses", list(ipv4)), optional(o, "ipv6EndpointAddresses", list(ipv6))...)
		n.FQDN = optional(o, "endpointFqdn", fqdn)
		if n.Addrs == nil && n.FQDN == "" { // NOTE 1
			a.bad("needs an address or endpointFqdn")
		}
	}
	return n
}

func readPFD(a at, v any) (d PFDData) {
	if o, ok := readObject(a, v); ok {
		d = PFDData{optional(o, "appIds", list(text)), optional(o, "afIds", list(text))}
	}
	return d
}

func readAFEvents(a at, v any) (e AFEvents) {
	if o, ok := readObject(a, v); ok {
		e = AFEvents{required(o, "afEvents", list(text)), optional(o, "afIds", list(text)), optional(o, "appIds", list(text))}
	}
	return e
}

func readML(a at, v any) (m MLInfo) {
	if o, ok := readObject(a, v); ok {
		m = MLInfo{optional(o, "mlAnalyticsIds", list(text)), optional(o, "snssaiList", list(readSNSSAI)), optional(o, "trackingAreaList", list(readTAI))}
	}
	return m
}

func readTMGIRange(a at, v any) (r TMGIRange) {
	if o, ok := readObject(a, v); ok {
		r = TMGIRange{required(o, "plmnId", readPLMN), strings.ToLower(required(o, "mbsServiceIdStart", sd)), strings.ToLower(required(o, "mbsServiceIdEnd", sd))}
		r.PLMN.NID = strings.ToLower(optional(o, "nid", nid))
		if r.Start > r.End {
			a.bad("ends before it starts")
		}
	}
	return r
}

func readSessionID(a at, v any) (s SessionID) {
	o, ok := readObject(a, v)
	if !ok {
		return s
	}
	if t := present(o, "tmgi", anObject); t != nil && t.m != nil {
		s.Service = strings.ToLower(required(*t, "mbsServiceId", sd))
		s.PLMN = required(*t, "plmnId", readPLMN)
		s.PLMN.NID = strings.ToLower(optional(o, "nid", nid))
	}
	if x := present(o, "ssm", anObject); x != nil && x.m != nil {
		s.Source, s.Destination = required(*x, "sourceIpAddr", readIPAddr), required(*x, "destIpAddr", readIPAddr)
	}
	if o.m["tmgi"] == nil && o.m["ssm"] == nil {
		a.bad("needs tmgi or ssm")
	}
	return s
}

func readSession(a at, v any) (s Session) {
	o, ok := readObject(a, v)
	if !ok {
		return s
	}
	s.ID = required(o, "mbsSessionId", readSessionID)
	for _, e := range optional(o, "mbsAreaSessions", entries(func(a at, v any) (tais []TAI) {
		if o, ok := readObject(a, v); ok {
			if area := required(o, "mbsServiceArea", anObject); area.m != nil { // TS 29.571 §5.9.4.4
				tais = optional(area, "taiList", list(readTAI))
				tais = append(tais, optional(area, "ncgiList", list(func(a at, v any) (t TAI) {
					if o, ok := readObject(a, v); ok {
						t = required(o, "tai", readTAI)
					}
					return t
				}))...)
			}
		}
		return tais
	}, 0)) {
		if s.Areas == nil {
			s.Areas = map[string][]TAI{}
		}
		s.Areas[e.key] = e.value
	}
	return s
}

// readSlices reads the S-NSSAIs of an xxxInfo; dnns is the name of the list in each.
func readSlice(dnns string) reader[Slice] {
	// The DNN itself is not checked: §6.1.6.2.30 NOTE 1 allows an invalid one.
	dnn := func(a at, v any) (d DNN) {
		if o, ok := readObject(a, v); ok {
			d = DNN{required(o, "dnn", text), optional(o, "dnaiList", list(text)), optional(o, "pduSessionTypes", list(text)),
				optional(o, "ipv4IndexList", list(ipIndex)), optional(o, "ipv6IndexList", list(ipIndex))}
		}
		return d
	}
	return func(a at, v any) (s Slice) {
		if o, ok := readObject(a, v); ok {
			s = Slice{required(o, "sNssai", readSNSSAI), required(o, dnns, list(dnn)), optional(o, "redundantTransport", boolean)}
		}
		return s
	}
}

func readFlags(o object, names ...string) (f map[string]bool) {
	for _, n := range names {
		if v := present(o, n, boolean); v != nil {
			if f == nil {
				f = map[string]bool{}
			}
			f[n] = *v
		}
	}
	return f
}

func readSUCI(a at, v any) (s SUCIInfo) {
	if o, ok := readObject(a, v); ok {
		s = SUCIInfo{optional(o, "routingInds", list(routingInd)), optional(o, "hNwPubKeyIds", list(integer(0, 255)))}
	}
	return s
}

func readShared(a at, v any) (p Pattern) {
	if o, ok := readObject(a, v); ok {
		p = optional(o, "pattern", pattern)
	}
	return p
}

var (
	groupID  = matching(`[A-Fa-f0-9]{8}-[0-9]{3}-[0-9]{2,3}-(?:[A-Fa-f0-9][A-Fa-f0-9]){1,10}`, "an internal group identifier") // TS 29.571 §5.3.2
	plmnText = matching(`[0-9]{5,6}`, "an MCC and MNC")                                                                        // §6.1.6.2.34
	number15 = matching(`[0-9]{5,15}`, "5 to 15 digits")                                                                       // §6.1.6.2.47
	// §6.1.6.2.13: "each two characters shall represent one octet".
	octets = matching(`(?:[A-Fa-f0-9]{2})+`, "octets in hexadecimal")
)

// infoOf are the attributes that readInfo reads, by NF type. There is also the one
// with "List" at the end.
var infoOf = map[string]string{
	"UPF": "upfInfo", "BSF": "bsfInfo", "CHF": "chfInfo", "HSS": "hssInfo", "NEF": "nefInfo", "NWDAF": "nwdafInfo", "LMF": "lmfInfo",
	"GMLC": "gmlcInfo", "PCSCF": "pcscfInfo", "UDSF": "udsfInfo", "SCP": "scpInfo", "SEPP": "seppInfo", "MFAF": "mfafInfo",
	"EASDF": "easdfInfo", "DCCF": "dccfInfo", "NSACF": "nsacfInfo", "MB_SMF": "mbSmfInfo", "TSCTSF": "tsctsfInfo",
	"MB_UPF": "mbUpfInfo", "NSSAAF": "nssaafInfo",
}

func readInfo(nfType string) reader[Info] {
	return func(a at, v any) (i Info) {
		o, ok := readObject(a, v)
		if !ok {
			return i
		}
		ids, names := func(name string) []Range { return optional(o, name, list(readRange(digits))) }, func(name string) []string { return optional(o, name, list(text)) }
		i.GroupID = optional(o, "groupId", text)
		i.Area = readArea(o)
		switch nfType {
		case "UPF", "MB_UPF":
			i.Slices = required(o, map[string]string{"UPF": "sNssaiUpfInfoList", "MB_UPF": "sNssaiMbUpfInfoList"}[nfType], list(readSlice("dnnUpfInfoList")))
			i.ServingAreas = append(names("smfServingArea"), names("mbSmfServingArea")...)
			i.PDUTypes = names("pduSessionTypes")
			i.PFCP = optional(o, "supportedPfcpFeatures", octets)
			for n, name := range []string{"wAgfInfo", "tngfInfo", "twifInfo"} {
				i.Collocated[n] = present(o, name, readN3)
			}
			i.Flags = readFlags(o, "iwkEpsInd", "ueIpAddrInd", "redundantGtpu", "ipups", "dataForwarding")
			if c := present(o, "atsssCapability", anObject); c != nil {
				i.Flags = join(i.Flags, readFlags(*c, "atsssLL", "mptcp", "rttWithoutPmf"))
			}
		case "BSF":
			i.IPv4 = optional(o, "ipv4AddressRanges", list(readAddrs(ipv4Whole)))
			i.IPv6 = optional(o, "ipv6PrefixRanges", list(readAddrs(ipv6Prefix)))
			i.DNNs, i.IPDomains = names("dnnList"), names("ipDomainList")
			i.SUPIs, i.GPSIs = ids("supiRanges"), ids("gpsiRanges")
		case "PCSCF":
			i.IPv4 = optional(o, "servedIpv4AddressRanges", list(readAddrs(ipv4Whole)))
			i.IPv6 = optional(o, "servedIpv6PrefixRanges", list(readAddrs(ipv6Prefix)))
			i.DNNs = names("dnnList")
		case "CHF":
			i.SUPIs, i.GPSIs = ids("supiRangeList"), ids("gpsiRangeList")
			i.PLMNRanges = optional(o, "plmnRangeList", list(readRange(plmnText)))
		case "HSS":
			i.IMSIs, i.MSISDNs = ids("imsiRanges"), ids("msisdnRanges")
			i.PrivateIDs, i.PublicIDs = ids("imsPrivateIdentityRanges"), ids("imsPublicIdentityRanges")
			i.ExternalGroups = ids("externalGroupIdentifiersRanges")
		case "NEF":
			i.NEFID = optional(o, "nefId", text)
			i.PFD, i.AFEvents = present(o, "pfdData", readPFD), present(o, "afEeData", readAFEvents)
			i.DNAIs = names("dnaiList")
			i.Flags = readFlags(o, "uasNfFunctionalityInd")
		case "NWDAF", "DCCF", "MFAF":
			i.EventIDs, i.NWDAFEvents = names("eventIds"), names("nwdafEvents")
			i.ServingTypes, i.ServingSets = names("servingNfTypeList"), names("servingNfSetIdList")
			i.Delay = present(o, "analyticsDelay", integer(0, 1<<31-1))
			i.ML = optional(o, "mlAnalyticsList", list(readML))
			if c := present(o, "nwdafCapability", anObject); c != nil {
				i.Flags = readFlags(*c, "analyticsAggregation", "analyticsMetadataProvisioning")
			}
		case "LMF", "GMLC":
			i.ClientTypes, i.ANTypes, i.RATTypes = names("servingClientTypes"), names("servingAnNodeTypes"), names("servingRatTypes")
			i.LMFID = optional(o, "lmfId", text)
			i.GMLCNumbers = optional(o, "gmlcNumbers", list(number15))
		case "UDSF":
			i.SUPIs = ids("supiRanges")
			for _, e := range optional(o, "storageIdRanges", entries(list(readRange(digits)), 0)) {
				if i.Storage == nil {
					i.Storage = map[string][]Range{}
				}
				i.Storage[e.key] = e.value
			}
		case "SCP", "SEPP":
			i.Domains = optional(o, "addressDomains", list(pattern))
			i.IPv4 = append(optional(o, "ipv4Addresses", list(single(ipv4Whole))), optional(o, "ipv4AddrRanges", list(readAddrs(ipv4Whole)))...)
			i.IPv6 = append(optional(o, "ipv6Prefixes", list(single(ipv6Prefix))), optional(o, "ipv6PrefixRanges", list(readAddrs(ipv6Prefix)))...)
			i.Reach = optional(o, "ipReachability", text)
			i.ServedSets = names("servedNfSetIdList")
			i.RemotePLMNs, i.RemoteSNPNs = optional(o, "remotePlmnList", list(readPLMN)), optional(o, "remoteSnpnList", list(readSNPN))
		case "EASDF":
			i.Slices = optional(o, "sNssaiEasdfInfoList", list(readSlice("dnnEasdfInfoList")))
			i.UPFAddrs = optional(o, "upfN6IpAddressList", list(readIPAddr))
		case "NSACF":
			if c := required(o, "nsacfCapability", anObject); c.m != nil {
				i.Flags = readFlags(c, "supportUeSAC", "supportPduSAC")
			}
			i.NSACAreas = names("nsacSaiList")
		case "TSCTSF", "NSSAAF", "MB_SMF":
			for _, e := range optional(o, "sNssaiInfoList", entries(readSlice("dnnInfoList"), 32)) {
				i.Slices = append(i.Slices, e.value)
			}
			i.SUPIs, i.GPSIs, i.ExternalGroups = ids("supiRanges"), ids("gpsiRanges"), ids("externalGroupIdentifiersRanges")
			i.InternalGroups = optional(o, "internalGroupIdentifiersRanges", list(readRange(groupID)))
			for _, e := range optional(o, "tmgiRangeList", entries(readTMGIRange, 32)) {
				i.TMGIs = append(i.TMGIs, e.value)
			}
			for _, e := range optional(o, "mbsSessionList", entries(readSession, 32)) {
				i.Sessions = append(i.Sessions, e.value)
			}
		}
		return i
	}
}

func join(a, b map[string]bool) map[string]bool {
	if a == nil {
		return b
	}
	for k, v := range b {
		a[k] = v
	}
	return a
}

// DefaultSubscription is what a discovery asks of a DefaultNotificationSubscription
// (§6.1.6.2.4).
type DefaultSubscription struct{ Type, N1, N2 string }

func readDefaultSubscriptions(o object) []DefaultSubscription {
	return optional(o, "defaultNotificationSubscriptions", list(func(a at, v any) (d DefaultSubscription) {
		if o, ok := readObject(a, v); ok {
			d = DefaultSubscription{required(o, "notificationType", text), optional(o, "n1MessageClass", text), optional(o, "n2InformationClass", text)}
		}
		return d
	}))
}

// VendorFeatures are "code name version", of a map by the code of the vendor.
type VendorFeatures []string

func readVendorFeatures(a at, v any) (out VendorFeatures) {
	for _, e := range entries(list(func(a at, v any) (s string) {
		if o, ok := readObject(a, v); ok {
			s = strconv.Quote(required(o, "featureName", text)) + strconv.Quote(required(o, "featureVersion", text))
		}
		return s
	}), 0)(a, v) {
		for _, f := range e.value {
			out = append(out, fmt.Sprintf("%q %s", e.key, f))
		}
	}
	return out
}

func (f VendorFeatures) all(want VendorFeatures) bool {
	return !anyOf(want, func(x string) bool { return !slices.Contains(f, x) })
}

// version is an API version, compared "numerically, from left to right" by its
// Major, Minor, and Patch fields.
type version [3]int

func readVersion(s string) (v version, ok bool) {
	for i, f := range strings.SplitN(s, ".", 4) {
		if i == 3 {
			break
		}
		digits := f[:len(f)-len(strings.TrimLeft(f, "0123456789"))]
		n, err := strconv.Atoi(digits)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// matchVersion compares with an API Version Indication, such as ">=1.2.0" or "^2"
// (preferred-api-versions in table 6.2.3.2.3.1-1).
func matchVersion(want, have string) bool {
	number := strings.TrimLeftFunc(want, func(r rune) bool { return r < '0' || r > '9' })
	operator := want[:len(want)-len(number)]
	w, ok1 := readVersion(number)
	h, ok2 := readVersion(have)
	c := slices.Compare(h[:], w[:])
	switch operator {
	case ">":
		return ok1 && ok2 && c > 0
	case ">=":
		return ok1 && ok2 && c >= 0
	case "<":
		return ok1 && ok2 && c < 0
	case "<=":
		return ok1 && ok2 && c <= 0
	case "^":
		return ok1 && ok2 && h[0] == w[0]
	}
	return number == have // "If no operator or an unknown operator is provided [...] "=""
}
