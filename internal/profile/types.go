package profile

import (
	"net/netip"
	"strings"
	"time"
)

// PLMN is a PlmnId, or a PlmnIdNid if NID is set (TS 29.571 §5.4.4.3, §5.4.4.33).
type PLMN struct{ MCC, MNC, NID string }

func readPLMN(a at, v any) (p PLMN) {
	if o, ok := readObject(a, v); ok {
		p = PLMN{MCC: required(o, "mcc", mcc), MNC: required(o, "mnc", mnc)}
	}
	return p
}

func readPLMNNID(a at, v any) PLMN {
	p := readPLMN(a, v)
	if o, ok := v.(map[string]any); ok {
		p.NID = strings.ToLower(optional(object{a, o}, "nid", nid))
	}
	return p
}

// readSNPN reads a PlmnIdNid that stands for an SNPN: with a NID.
func readSNPN(a at, v any) PLMN {
	p := readPLMNNID(a, v)
	if o, ok := v.(map[string]any); ok && o["nid"] == nil {
		a.c.add("MANDATORY_IE_MISSING", a.child("nid", true).path, "is missing")
	}
	return p
}

// SNSSAI is an ExtSnssai (TS 29.571 §5.4.5.1). Hexadecimal digits are in lower
// case.
type SNSSAI struct {
	SST        int
	SD         string // "" without
	SDRanges   []SDRange
	WildcardSD bool
}

// SDRange is from Start to End, both included.
type SDRange struct{ Start, End string }

func readSNSSAI(a at, v any) (s SNSSAI) {
	o, ok := readObject(a, v)
	if !ok {
		return s
	}
	s.SST = required(o, "sst", integer(0, 255))
	s.SD = strings.ToLower(optional(o, "sd", sd))
	s.SDRanges = optional(o, "sdRanges", list(func(a at, v any) (r SDRange) {
		if o, ok := readObject(a, v); ok {
			r = SDRange{strings.ToLower(required(o, "start", sd)), strings.ToLower(required(o, "end", sd))}
			if r.Start > r.End {
				a.bad("ends before it starts")
			}
		}
		return r
	}))
	s.WildcardSD = optional(o, "wildcardSd", boolean)
	// TS 29.571 §5.4.5.1 NOTE.
	_, ranges := o.m["sdRanges"]
	_, wildcard := o.m["wildcardSd"]
	if ranges && wildcard {
		a.bad("has both sdRanges and wildcardSd")
	}
	if (ranges || wildcard) && s.SD == "" {
		a.bad("needs sd next to sdRanges or wildcardSd")
	}
	return s
}

// PLMNSNSSAIs are the S-NSSAIs in one PLMN (§6.1.6.2.44).
type PLMNSNSSAIs struct {
	PLMN    PLMN
	SNSSAIs []SNSSAI
}

func readPLMNSNSSAIs(a at, v any) (p PLMNSNSSAIs) {
	if o, ok := readObject(a, v); ok {
		p.PLMN = required(o, "plmnId", readPLMN)
		p.PLMN.NID = strings.ToLower(optional(o, "nid", nid))
		p.SNSSAIs = required(o, "sNssaiList", list(readSNSSAI))
	}
	return p
}

// TAI is a tracking area (TS 29.571 §5.4.4.4). TAC is in lower case.
type TAI struct {
	PLMN PLMN
	TAC  string
}

func readTAI(a at, v any) (t TAI) {
	if o, ok := readObject(a, v); ok {
		t.PLMN = required(o, "plmnId", readPLMN)
		t.PLMN.NID = strings.ToLower(optional(o, "nid", nid))
		t.TAC = strings.ToLower(required(o, "tac", tac))
	}
	return t
}

// TAIRange is a TaiRange (§6.1.6.2.27).
type TAIRange struct {
	PLMN PLMN
	TACs []Range
}

func readTAIRange(a at, v any) (t TAIRange) {
	if o, ok := readObject(a, v); ok {
		t.PLMN = required(o, "plmnId", readPLMN)
		t.PLMN.NID = strings.ToLower(optional(o, "nid", nid))
		t.TACs = required(o, "tacRangeList", list(readRange(tac)))
	}
	return t
}

// Range is a SupiRange, IdentityRange or TacRange (§6.1.6.2.9, .10, .28):
// either from Start to End, both included, or a pattern.
type Range struct {
	Start, End string
	Pattern    *Pattern
}

func readRange(value reader[string]) reader[Range] {
	return func(a at, v any) (r Range) {
		o, ok := readObject(a, v)
		if !ok {
			return r
		}
		r.Start = strings.ToLower(optional(o, "start", value))
		r.End = strings.ToLower(optional(o, "end", value))
		r.Pattern = present(o, "pattern", pattern)
		// "Either the start and end attributes, or the pattern attribute, shall be
		// present."
		_, start := o.m["start"]
		_, end := o.m["end"]
		if start != end || start == (r.Pattern != nil) {
			a.bad("needs either start and end, or pattern")
		} else if start && len(r.Start) == len(r.End) && r.Start > r.End {
			a.bad("ends before it starts")
		}
		return r
	}
}

// GUAMI is a globally unique AMF identifier (TS 29.571 §5.3.4.1), in lower case.
type GUAMI struct {
	PLMN  PLMN
	AMFID string
}

func readGUAMI(a at, v any) (g GUAMI) {
	if o, ok := readObject(a, v); ok {
		g = GUAMI{required(o, "plmnId", readPLMNNID), strings.ToLower(required(o, "amfId", amfID))}
	}
	return g
}

// Area is where an AMF or SMF can be chosen: anywhere if both lists are empty.
type Area struct {
	TAIs      []TAI
	TAIRanges []TAIRange
}

func readArea(o object) Area {
	return Area{optional(o, "taiList", list(readTAI)), optional(o, "taiRangeList", list(readTAIRange))}
}

// AMFInfo is §6.1.6.2.11.
type AMFInfo struct {
	RegionID, SetID string
	GUAMIs          []GUAMI
	Area            Area
	BackupFailure   []GUAMI
	BackupRemoval   []GUAMI
	More            Info
}

func readAMFInfo(a at, v any) (i AMFInfo) {
	if o, ok := readObject(a, v); ok {
		i.RegionID = strings.ToLower(required(o, "amfRegionId", amfRegionID))
		i.SetID = strings.ToLower(required(o, "amfSetId", amfSetID))
		i.GUAMIs = required(o, "guamiList", list(readGUAMI))
		i.Area = readArea(o)
		i.BackupFailure = optional(o, "backupInfoAmfFailure", list(readGUAMI))
		i.BackupRemoval = optional(o, "backupInfoAmfRemoval", list(readGUAMI))
		i.More.Flags = readFlags(o, "amfOnboardingCapability", "highLatencyCom")
	}
	return i
}

// SMFInfo is §6.1.6.2.12.
type SMFInfo struct {
	Slices      []Slice
	Area        Area
	AccessTypes []string // none: all
	Priority    *int
	More        Info
}

func readSMFInfo(a at, v any) (i SMFInfo) {
	o, ok := readObject(a, v)
	if !ok {
		return i
	}
	i.Slices = required(o, "sNssaiSmfInfoList", list(readSlice("dnnSmfInfoList")))
	i.Area = readArea(o)
	i.AccessTypes = optional(o, "accessType", list(text))
	i.Priority = present(o, "priority", integer(0, 65535))
	if name := optional(o, "pgwFqdn", fqdn); name != "" {
		i.More.PGWs = append(i.More.PGWs, name)
	}
	i.More.PGWs = append(i.More.PGWs, optional(o, "pgwFqdnList", list(fqdn))...)
	i.More.PGWAddrs = optional(o, "pgwIpAddrList", list(readIPAddr))
	i.More.Flags = readFlags(o, "vsmfSupportInd", "ismfSupportInd", "smfOnboardingCapability", "smfUPRPCapability")
	return i
}

// UserInfo tells which subscribers an UDM, UDR, AUSF or PCF serves (§6.1.6.2.6
// to .8, .20). Attributes that a type does not have are empty.
type UserInfo struct {
	GroupID           string
	SUPIs             []Range
	GPSIs             []Range
	ExternalGroups    []Range
	RoutingIndicators []string
	DNNs              []string
	DataSets          []string
	SharedData        bool // has sharedDataIdRanges
	More              Info
}

func readUserInfo(a at, v any) (i UserInfo) {
	if o, ok := readObject(a, v); ok {
		i.GroupID = optional(o, "groupId", text)
		i.SUPIs = optional(o, "supiRanges", list(readRange(digits)))
		i.GPSIs = optional(o, "gpsiRanges", list(readRange(digits)))
		i.ExternalGroups = optional(o, "externalGroupIdentifiersRanges", list(readRange(digits)))
		i.RoutingIndicators = optional(o, "routingIndicators", list(routingInd))
		i.DNNs = optional(o, "dnnList", list(text))
		i.SharedData = o.m["sharedDataIdRanges"] != nil
		i.DataSets = optional(o, "supportedDataSets", list(text))
		i.More.SharedData = optional(o, "sharedDataIdRanges", list(readShared))
		i.More.InternalGroups = optional(o, "internalGroupIdentifiersRanges", list(readRange(groupID)))
		i.More.SUCI = optional(o, "suciInfos", list(readSUCI))
		i.More.Flags = readFlags(o, "v2xSupportInd", "proseSupportInd")
		for name, flags := range map[string][]string{"v2xCapability": v2xFlags, "proseCapability": proseFlags} {
			if c := present(o, name, anObject); c != nil {
				i.More.Flags = join(i.More.Flags, readFlags(*c, flags...))
			}
		}
	}
	return i
}

// Allowed says who may use an NF or service. nil is no restriction (§6.1.6.2.3
// NOTE 5), but for SNPNs, where it is only those of the profile.
type Allowed struct {
	PLMNs     []PLMN
	SNPNs     []PLMN
	NFTypes   []string
	NFDomains []Pattern
	SNSSAIs   []SNSSAI
}

func readAllowed(o object) Allowed {
	return Allowed{
		PLMNs:     optional(o, "allowedPlmns", list(readPLMN)),
		SNPNs:     optional(o, "allowedSnpns", list(readSNPN)),
		NFTypes:   optional(o, "allowedNfTypes", list(text)),
		NFDomains: optional(o, "allowedNfDomains", list(pattern)),
		SNSSAIs:   optional(o, "allowedNssais", list(readSNSSAI)),
	}
}

// Rating is what a consumer uses to choose. nil is not given.
type Rating struct{ Priority, Capacity, Load *int }

func readRating(o object) Rating {
	return Rating{present(o, "priority", integer(0, 65535)), present(o, "capacity", integer(0, 65535)),
		present(o, "load", integer(0, 100))}
}

// Service is an NFService (§6.1.6.2.3).
type Service struct {
	ID, Name, Scheme, Status string
	FQDN, InterPLMNFQDN      string
	Versions                 []string // as in the URI: "v1"
	FullVersions             []string // such as "1.2.0"
	VendorFeatures           VendorFeatures
	Subscriptions            []DefaultSubscription
	EndPoints                []EndPoint
	Allowed                  Allowed
	Rating                   Rating
	SNSSAIs                  []SNSSAI
	PerPLMN                  []PLMNSNSSAIs
	SetIDs                   []string
	TypeScopes               map[string][]string // allowedOperationsPerNfType
	InstanceScopes           map[string][]string // allowedOperationsPerNfInstance, by ID in lower case
	OAuth2, NoOAuth2         []PLMN              // perPlmnOauth2ReqList
	doc                      any
}

// EndPoint is an IpEndPoint (§6.1.6.2.5). The address can be absent, and Port
// too: -1.
type EndPoint struct {
	Addr netip.Addr
	Port int
}

func readService(a at, v any) (s Service) {
	o, ok := readObject(a, v)
	if !ok {
		return s
	}
	s.doc = v
	s.ID = required(o, "serviceInstanceId", text)
	s.Name = required(o, "serviceName", text)
	s.Versions = required(o, "versions", list(func(a at, v any) (version string) {
		if o, ok := readObject(a, v); ok {
			version = required(o, "apiVersionInUri", text)
			s.FullVersions = append(s.FullVersions, required(o, "apiFullVersion", text))
			optional(o, "expiry", dateTime)
		}
		return version
	}))
	seen := map[string]bool{}
	for _, v := range s.Versions {
		if seen[v] { // "shall have distinct unique values"
			o.child("versions", true).bad("has apiVersionInUri %.20q twice", v)
			break
		}
		seen[v] = true
	}
	s.Scheme = required(o, "scheme", text)
	s.Status = required(o, "nfServiceStatus", text)
	s.VendorFeatures = optional(o, "supportedVendorSpecificFeatures", readVendorFeatures)
	s.Subscriptions = readDefaultSubscriptions(o)
	s.FQDN = optional(o, "fqdn", fqdn)
	s.InterPLMNFQDN = optional(o, "interPlmnFqdn", fqdn)
	s.EndPoints = optional(o, "ipEndPoints", list(readEndPoint))
	s.Allowed = readAllowed(o)
	s.Rating = readRating(o)
	optional(o, "loadTimeStamp", dateTime)
	optional(o, "recoveryTime", dateTime)
	s.SNSSAIs = optional(o, "sNssais", list(readSNSSAI))
	s.PerPLMN = optional(o, "perPlmnSnssaiList", list(readPLMNSNSSAIs))
	s.SetIDs = optional(o, "nfServiceSetIdList", list(text))
	s.TypeScopes = scopes(o, "allowedOperationsPerNfType", func(k string) string { return k })
	s.InstanceScopes = scopes(o, "allowedOperationsPerNfInstance", strings.ToLower)
	if l := present(o, "perPlmnOauth2ReqList", anObject); l != nil { // §6.1.6.2.102
		s.OAuth2 = optional(*l, "oauth2RequiredPlmnIdList", list(readPLMN))
		s.NoOAuth2 = optional(*l, "oauth2NotRequiredPlmnIdList", list(readPLMN))
		if overlap(s.OAuth2, s.NoOAuth2) { // NOTE 1
			l.bad("has a PLMN in both lists")
		}
	}
	return s
}

func anObject(a at, v any) object { o, _ := readObject(a, v); return o }

// scopes reads a map(array(string)); nil if it is absent.
func scopes(o object, name string, key func(string) string) map[string][]string {
	l := optional(o, name, entries(list(text), 0))
	if l == nil {
		return nil
	}
	m := make(map[string][]string, len(l))
	for _, e := range l {
		k := key(e.key)
		m[k] = append(m[k], e.value...)
	}
	return m
}

func readEndPoint(a at, v any) EndPoint {
	e := EndPoint{Port: -1}
	o, ok := readObject(a, v)
	if !ok {
		return e
	}
	v4, v6 := present(o, "ipv4Address", ipv4), present(o, "ipv6Address", ipv6)
	switch {
	case v4 != nil && v6 != nil: // NOTE 1: "At most one occurrence of either"
		a.bad("has both ipv4Address and ipv6Address")
	case v4 != nil:
		e.Addr = *v4
	case v6 != nil:
		e.Addr = *v6
	}
	if p := present(o, "port", integer(0, 65535)); p != nil {
		e.Port = *p
	}
	return e
}

// fields are the attributes of an NFProfile that we use (§6.1.6.2.2).
type fields struct {
	ID, Type, Status    string // ID is in lower case
	HeartBeatTimer      int    // seconds; 0 is not given
	PLMNs, SNPNs        []PLMN
	SNSSAIs             []SNSSAI
	PerPLMN             []PLMNSNSSAIs
	NSIs                []string
	FQDN, InterPLMNFQDN string
	IPv4, IPv6          []netip.Addr
	Allowed             Allowed
	Rating              Rating
	LoadTime, Recovery  *time.Time
	Locality            string
	ServingScope        []string
	SetIDs              []string
	SCPDomains          []string
	Onboarding          bool

	// Each has the entries of xxxInfo and of xxxInfoList.
	AMF                 []AMFInfo
	SMF                 []SMFInfo
	UDM, UDR, AUSF, PCF []UserInfo
	Infos               []Info // of the other types in infoOf

	CollocatedTypes []string
	VendorFeatures  VendorFeatures
	Subscriptions   []DefaultSubscription

	Services []Service
}

// infos reads xxxInfo and xxxInfoList, whose keys have "a maximum of 32
// characters".
func infos[T any](o object, name string, read reader[T]) (out []T) {
	if i := present(o, name, read); i != nil {
		out = append(out, *i)
	}
	for _, e := range optional(o, name+"List", entries(read, 32)) {
		out = append(out, e.value)
	}
	return out
}

func readFields(o object) (f fields) {
	f.ID = strings.ToLower(required(o, "nfInstanceId", uuid4))
	f.Type = required(o, "nfType", text)     // §5.2.2.2.2: any custom type is allowed
	f.Status = required(o, "nfStatus", text) // a later release may add values
	f.HeartBeatTimer = optional(o, "heartBeatTimer", integer(1, 1<<31-1))
	f.PLMNs = optional(o, "plmnList", list(readPLMN))
	f.SNPNs = optional(o, "snpnList", list(readSNPN))
	f.SNSSAIs = optional(o, "sNssais", list(readSNSSAI))
	f.PerPLMN = optional(o, "perPlmnSnssaiList", list(readPLMNSNSSAIs))
	f.NSIs = optional(o, "nsiList", list(text))
	f.FQDN = optional(o, "fqdn", fqdn)
	f.InterPLMNFQDN = optional(o, "interPlmnFqdn", fqdn)
	f.IPv4 = optional(o, "ipv4Addresses", list(ipv4))
	f.IPv6 = optional(o, "ipv6Addresses", list(ipv6))
	f.Allowed = readAllowed(o)
	f.Rating = readRating(o)
	f.LoadTime = present(o, "loadTimeStamp", dateTime)
	f.Recovery = present(o, "recoveryTime", dateTime)
	f.Locality = optional(o, "locality", text)
	f.ServingScope = optional(o, "servingScope", list(text))
	f.SetIDs = optional(o, "nfSetIdList", list(text))
	f.SCPDomains = optional(o, "scpDomains", list(text))
	f.Onboarding = optional(o, "onboardingCapability", boolean)
	f.AMF = infos(o, "amfInfo", readAMFInfo)
	f.SMF = infos(o, "smfInfo", readSMFInfo)
	f.UDM = infos(o, "udmInfo", readUserInfo)
	f.UDR = infos(o, "udrInfo", readUserInfo)
	f.AUSF = infos(o, "ausfInfo", readUserInfo)
	f.PCF = infos(o, "pcfInfo", readUserInfo)
	if name := infoOf[f.Type]; name != "" {
		f.Infos = infos(o, name, readInfo(f.Type))
	}
	f.CollocatedTypes = optional(o, "collocatedNfInstances", list(func(a at, v any) (nfType string) {
		if o, ok := readObject(a, v); ok {
			nfType = required(o, "nfType", text)
		}
		return nfType
	}))
	f.VendorFeatures = optional(o, "supportedVendorSpecificFeatures", readVendorFeatures)
	f.Subscriptions = readDefaultSubscriptions(o)
	f.Services = readServices(o)

	// NOTE 1: "At least one of the addressing parameters (fqdn, ipv4address or
	// ipv6adress) shall be included in the NF Profile."
	if o.m["fqdn"] == nil && o.m["ipv4Addresses"] == nil && o.m["ipv6Addresses"] == nil {
		o.c.add("MANDATORY_IE_MISSING", o.path+"/fqdn", "one of fqdn, ipv4Addresses and ipv6Addresses is needed")
	}
	for _, s := range f.Services {
		// §6.1.6.2.3 NOTE 8.
		if strings.EqualFold(s.Scheme, "https") && s.FQDN == "" && f.FQDN == "" {
			o.c.add("MANDATORY_IE_MISSING", o.path+"/fqdn", "a service with https needs an FQDN, its own or that of the profile")
			break
		}
	}
	return f
}

// readServices reads nfServiceList, a map by serviceInstanceId, and the older
// nfServices. An NF may send both, for older NRFs; of a service in both, the one
// in nfServiceList counts, as nfServices "is deprecated".
func readServices(o object) []Service {
	var out []Service
	inList := map[string]bool{}
	for _, e := range optional(o, "nfServiceList", entries(readService, 0)) {
		if e.key != e.value.ID && e.value.ID != "" {
			o.child("nfServiceList", false).child(e.key, false).bad("the key must be the serviceInstanceId")
		}
		inList[e.value.ID] = true
		out = append(out, e.value)
	}
	seen := map[string]bool{}
	for _, s := range optional(o, "nfServices", list(readService)) {
		if seen[s.ID] && s.ID != "" { // "Unique ID of the service instance"
			o.child("nfServices", false).bad("has serviceInstanceId %.40q twice", s.ID)
		}
		seen[s.ID] = true
		if !inList[s.ID] {
			out = append(out, s)
		}
	}
	return out
}
