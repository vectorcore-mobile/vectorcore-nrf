package profile

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/sbi"
)

// Subscription is a checked SubscriptionData (TS 29.510 §6.1.6.2.16). It never
// changes.
type Subscription struct {
	URI       string // of the notifications
	Requester Requester
	Validity  *time.Time // the hint of the NF
	Events    []string   // none: all

	// Features the requester has: §6.1.9.
	ServiceMap, InterPLMNFQDN bool

	Cond *Cond // nil: all NFs
	// More conditions on the NFs.
	plmn         *PLMN
	servingScope []string
	onboarding   *bool

	monitored, unmonitored [][]string // JSON Pointers

	doc map[string]any
}

// Cond is a SubscrCond (§6.1.6.2.35).
type Cond struct {
	InstanceID string // of an NfInstanceIdCond
	byID       bool   // for one or several named NFs
	matches    func(*Profile, *Requester) bool
	doc        any
}

// condAttributes are the attributes that tell the conditions apart, or belong to
// one of them. The alternatives are "mutually exclusive".
var condAttributes = map[string][]string{
	"nfInstanceId":     {"nfInstanceId"},
	"nfInstanceIdList": {"nfInstanceIdList"},
	"nfGroupId":        {"nfGroupId", "nfType"},
	"nfType":           {"nfType"},
	"serviceName":      {"serviceName"},
	"amf":              {"amfSetId", "amfRegionId"},
	"guamiList":        {"guamiList"},
	"snssaiList":       {"snssaiList", "nsiList"},
	"nfServiceSetId":   {"nfServiceSetId", "nfSetId"},
	"nfSetId":          {"nfSetId"},
	"scpDomains":       {"scpDomains", "nfTypeList"},

	// With a conditionType.
	"SERVICE_NAME_LIST_COND": {"serviceNameList"},
	"NF_GROUP_LIST_COND":     {"nfType", "nfGroupIdList"},
}

func condKind(o object) string {
	if t := optional(o, "conditionType", text); t != "" {
		return t
	}
	if o.m["amfSetId"] != nil || o.m["amfRegionId"] != nil {
		return "amf"
	}
	// The order matters: nfGroupId comes with nfType, nfServiceSetId with nfSetId.
	for _, k := range []string{"nfInstanceId", "nfInstanceIdList", "nfGroupId", "nfType", "serviceName", "guamiList", "snssaiList",
		"nfServiceSetId", "nfSetId", "scpDomains"} {
		if _, ok := o.m[k]; ok {
			return k
		}
	}
	return ""
}

func anyOf[T any](list []T, match func(T) bool) bool { return slices.ContainsFunc(list, match) }

func readCond(a at, v any) *Cond {
	o, ok := readObject(a, v)
	if !ok {
		return nil
	}
	kind := condKind(o)
	own, known := condAttributes[kind]
	if !known {
		// UPF_COND, NWDAF_COND, NEF_COND, DCCF_COND and later ones.
		a.bad("this NRF does not have the condition %.40q", kind)
		return nil
	}
	for _, names := range condAttributes {
		for _, n := range names {
			if _, there := o.m[n]; there && !slices.Contains(own, n) {
				a.bad("mixes the attributes of two conditions")
				return nil
			}
		}
	}
	c := &Cond{doc: v}
	service := func(names []string) func(*Profile, *Requester) bool {
		return func(p *Profile, r *Requester) bool {
			return anyOf(p.Services, func(s Service) bool { return slices.Contains(names, s.Name) && p.Allows(r, &s) })
		}
	}
	group := func(nfType string, ids []string) func(*Profile, *Requester) bool {
		return func(p *Profile, _ *Requester) bool {
			return p.Type == nfType && anyOf(p.groups(), func(g string) bool { return slices.Contains(ids, g) })
		}
	}
	switch kind {
	case "nfInstanceId":
		c.InstanceID, c.byID = strings.ToLower(required(o, kind, uuid4)), true
		c.matches = func(p *Profile, _ *Requester) bool { return p.ID == c.InstanceID }
	case "nfInstanceIdList":
		ids := required(o, kind, list(uuid4))
		c.byID = true
		c.matches = func(p *Profile, _ *Requester) bool {
			return anyOf(ids, func(id string) bool { return strings.EqualFold(id, p.ID) })
		}
	case "nfType":
		t := required(o, kind, text)
		c.matches = func(p *Profile, _ *Requester) bool { return p.Type == t }
	case "serviceName":
		c.matches = service([]string{required(o, kind, text)})
	case "SERVICE_NAME_LIST_COND":
		c.matches = service(required(o, "serviceNameList", list(text)))
	case "nfGroupId":
		c.matches = group(required(o, "nfType", text), []string{required(o, kind, text)})
	case "NF_GROUP_LIST_COND":
		c.matches = group(required(o, "nfType", text), required(o, "nfGroupIdList", list(text)))
	case "amf":
		set, region := strings.ToLower(optional(o, "amfSetId", amfSetID)), strings.ToLower(optional(o, "amfRegionId", amfRegionID))
		c.matches = func(p *Profile, _ *Requester) bool {
			return anyOf(p.AMF, func(i AMFInfo) bool { return (set == "" || i.SetID == set) && (region == "" || i.RegionID == region) })
		}
	case "guamiList":
		guamis := required(o, kind, list(readGUAMI))
		c.matches = func(p *Profile, _ *Requester) bool {
			return anyOf(p.AMF, func(i AMFInfo) bool { return overlap(i.GUAMIs, guamis) })
		}
	case "snssaiList":
		slices, nsis := required(o, kind, list(readSNSSAI)), optional(o, "nsiList", list(text))
		c.matches = func(p *Profile, _ *Requester) bool {
			return anyOf(slices, p.supports) && (nsis == nil || overlap(p.NSIs, nsis))
		}
	case "nfSetId", "nfServiceSetId":
		// TS 23.003 §28.12, §28.13: set IDs are compared without regard to case.
		has := func(list []string, id string) bool {
			return anyOf(list, func(s string) bool { return strings.EqualFold(s, id) })
		}
		set, serviceSet := "", ""
		if kind == "nfSetId" {
			set = required(o, "nfSetId", text)
		} else {
			serviceSet, set = required(o, kind, text), optional(o, "nfSetId", text)
		}
		c.matches = func(p *Profile, r *Requester) bool {
			return (set == "" || has(p.SetIDs, set)) && (serviceSet == "" ||
				anyOf(p.Services, func(s Service) bool { return has(s.SetIDs, serviceSet) && p.Allows(r, &s) }))
		}
	case "scpDomains":
		domains, types := required(o, kind, list(text)), optional(o, "nfTypeList", list(text))
		c.matches = func(p *Profile, _ *Requester) bool {
			return overlap(p.SCPDomains, domains) && (types == nil || slices.Contains(types, p.Type))
		}
	}
	return c
}

// groups returns the group IDs of the NF.
func (p *Profile) groups() []string {
	out := slices.Clone(p.Groups)
	for _, l := range [][]UserInfo{p.UDM, p.UDR, p.AUSF, p.PCF} {
		for _, i := range l {
			if i.GroupID != "" {
				out = append(out, i.GroupID)
			}
		}
	}
	return out
}

func pointer(a at, v any) []string {
	s := text(a, v)
	p, err := jsondoc.ParsePointer(s)
	if s != "" && err != nil {
		a.bad("must be a JSON Pointer")
	}
	return p
}

// callback: TS 29.501 §4.4.3, a callback URI is absolute, without a query and
// fragment. Only http and https, for our own safety.
func callback(a at, v any) string {
	s := text(a, v)
	if u, err := url.Parse(s); s != "" && (err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(s, "#")) {
		a.bad("must be an absolute http or https URI without user, query and fragment")
	}
	return s
}

// features reads SupportedFeatures (TS 29.571 §5.2.2). It returns the first four.
func features(a at, v any) uint64 {
	s, ok := v.(string)
	if !ok || strings.Trim(s, "0123456789abcdefABCDEF") != "" {
		a.bad("must be hexadecimal")
		return 0
	}
	if s == "" {
		return 0
	}
	n, _ := strconv.ParseUint(s[len(s)-1:], 16, 8)
	return n
}

// ParseSubscription reads the body of a subscription request. own is the PLMNs
// of the NRF. The error is a *sbi.Problem.
func ParseSubscription(b []byte, maxDepth int, own []PLMN) (*Subscription, error) {
	v, err := jsondoc.Decode(b, maxDepth)
	if err != nil {
		return nil, malformed(err)
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, malformed(fmt.Errorf("the subscription must be an object"))
	}
	c := &check{what: "the subscription"}
	o := object{at{c, "", true}, doc}
	s := &Subscription{doc: doc}
	s.URI = required(o, "nfStatusNotificationUri", callback)
	optional(o, "reqNfInstanceId", uuid4)
	s.Cond = optional(o, "subscrCond", readCond)
	s.Validity = present(o, "validityTime", dateTime)
	s.Events = optional(o, "reqNotifEvents", list(text))
	s.Requester = Requester{
		NFType: optional(o, "reqNfType", text), FQDN: optional(o, "reqNfFqdn", fqdn),
		SNSSAIs: optional(o, "reqSnssais", list(readSNSSAI)), PerPLMN: optional(o, "reqPerPlmnSnssais", list(readPLMNSNSSAIs)),
		PLMNs: optional(o, "reqPlmnList", list(readPLMN)), SNPNs: optional(o, "reqSnpnList", list(readSNPN)),
	}
	if s.Requester.PLMNs == nil && s.Requester.SNPNs == nil {
		s.Requester.PLMNs = own // reqPlmnList is needed only in "a different PLMN"
	}
	s.plmn = present(o, "plmnId", readPLMN)
	if id := optional(o, "nid", nid); id != "" {
		if s.plmn == nil {
			o.child("nid", false).bad("needs plmnId")
		} else {
			s.plmn.NID = strings.ToLower(id)
		}
	}
	s.servingScope = optional(o, "servingScope", list(text))
	s.onboarding = present(o, "onboardingCapability", boolean)
	f := optional(o, "requesterFeatures", features)
	s.ServiceMap, s.InterPLMNFQDN = f&1 != 0, f&4 != 0
	optional(o, "notifCondition", func(a at, v any) (none struct{}) {
		if o, ok := readObject(a, v); ok {
			s.monitored = optional(o, "monitoredAttributes", list(pointer))
			s.unmonitored = optional(o, "unmonitoredAttributes", list(pointer))
			if (s.monitored == nil) == (s.unmonitored == nil) { // §6.1.6.2.43
				a.bad("needs one of monitoredAttributes and unmonitoredAttributes")
			}
		}
		return none
	})
	if err := c.problem(); err != nil {
		return nil, err
	}
	return s, nil
}

// JSON returns the subscription as it was received.
func (s *Subscription) JSON() []byte {
	b, _ := jsondoc.Encode(s.doc)
	return b
}

// Answer returns the subscription for an answer, with what the NRF decides.
// nrfFeatures is hexadecimal.
func (s *Subscription) Answer(id string, validity time.Time, nrfFeatures string) ([]byte, error) {
	doc := maps.Clone(s.doc)
	delete(doc, "requesterFeatures") // "Write-Only"
	doc["subscriptionId"] = id
	doc["validityTime"] = validity.UTC().Format(time.RFC3339)
	doc["nrfSupportedFeatures"] = nrfFeatures
	return jsondoc.Encode(doc)
}

// Context returns the SubscriptionContext for a notification (§6.1.6.2.107).
func (s *Subscription) Context(id string) map[string]any {
	m := map[string]any{"subscriptionId": id}
	if s.Cond != nil {
		m["subscrCond"] = s.Cond.doc
	}
	return m
}

// Wants tells if the subscriber asked for an event.
func (s *Subscription) Wants(event string) bool {
	return s.Events == nil || slices.Contains(s.Events, event)
}

// Covers tells if the subscriber is to be told of the NF: it asked for it, and
// it may know of it (§5.2.2.5.2). p can be nil.
func (s *Subscription) Covers(p *Profile) bool {
	return p != nil && p.VisibleTo(&s.Requester) && s.matches(p)
}

func (s *Subscription) matches(p *Profile) bool {
	if s.Cond != nil && !s.Cond.matches(p, &s.Requester) {
		return false
	}
	// §6.1.6.2.16 NOTE 7: not if the NFs are named by their IDs.
	if s.plmn != nil && (s.Cond == nil || !s.Cond.byID) {
		if list := p.PLMNs; s.plmn.NID == "" && !slices.Contains(list, *s.plmn) || s.plmn.NID != "" && !slices.Contains(p.SNPNs, *s.plmn) {
			return false
		}
	}
	// NOTE 4: an NF without a served area is not monitored.
	return (s.servingScope == nil || overlap(s.servingScope, p.ServingScope)) && (s.onboarding == nil || *s.onboarding == p.Onboarding)
}

// hidden are never in a notification (§6.1.6.2.2, §6.1.6.2.3).
var hidden = []string{"allowedPlmns", "allowedSnpns", "allowedNfTypes", "allowedNfDomains", "allowedNssais"}

// View returns the profile as the subscriber may see it.
func (s *Subscription) View(p *Profile) map[string]any {
	drop := func(m map[string]any) map[string]any {
		m = maps.Clone(m)
		for _, k := range hidden {
			delete(m, k)
		}
		if !s.InterPLMNFQDN { // §6.1.9
			delete(m, "interPlmnFqdn")
		}
		return m
	}
	doc := drop(p.doc)
	delete(doc, "nfServices")
	delete(doc, "nfServiceList")
	inMap, inList := map[string]any{}, []any{}
	for _, x := range p.Services {
		if p.Allows(&s.Requester, &x) {
			v := drop(x.doc.(map[string]any))
			inMap[x.ID], inList = v, append(inList, v)
		}
	}
	switch {
	case len(inList) == 0:
	case s.ServiceMap: // §6.1.6.2.16 NOTE 6
		doc["nfServiceList"] = inMap
	default:
		doc["nfServices"] = inList
	}
	return doc
}

// Trace returns the little that identifies an NF the subscriber may not see any
// more: nothing it did not know before.
func Trace(p *Profile) map[string]any {
	m := map[string]any{}
	for _, k := range []string{"nfInstanceId", "nfType", "nfStatus", "fqdn", "ipv4Addresses", "ipv6Addresses"} {
		if v, ok := p.doc[k]; ok {
			m[k] = v
		}
	}
	return m
}

// Changed tells if the subscriber is to be told of the change between two views,
// by its notifCondition (§6.1.6.2.43).
func (s *Subscription) Changed(old, new map[string]any) bool {
	if s.monitored != nil {
		return slices.ContainsFunc(s.monitored, func(p []string) bool { return !jsondoc.Equal(pick(old, p), pick(new, p)) })
	}
	// The time of a load is a part of it: who does not want "/load" does not want
	// its time either, and a time alone is no news.
	skip := append([][]string{{"loadTimeStamp"}, {"nfServices", "0", "loadTimeStamp"}}, s.unmonitored...)
	a, b := any(withoutServiceTimes(old)), any(withoutServiceTimes(new))
	for _, p := range skip {
		a, b = drop(a, p), drop(b, p)
	}
	return !jsondoc.Equal(a, b)
}

// withoutServiceTimes removes loadTimeStamp from the services in nfServiceList.
func withoutServiceTimes(doc map[string]any) map[string]any {
	m, ok := doc["nfServiceList"].(map[string]any)
	if !ok {
		return doc
	}
	n := make(map[string]any, len(m))
	for k, v := range m {
		n[k] = drop(v, []string{"loadTimeStamp"})
	}
	doc = maps.Clone(doc)
	doc["nfServiceList"] = n
	return doc
}

// absent is what pick finds where nothing is. JSON has no empty name in our
// profiles that could be mistaken for it.
var absent = map[string]any{"": "absent"}

// pick returns the value at p. An index of an array stands for all its elements
// (§6.1.6.2.16 NOTE 5).
func pick(v any, p []string) any {
	if len(p) == 0 {
		return v
	}
	switch v := v.(type) {
	case map[string]any:
		if x, ok := v[p[0]]; ok {
			return pick(x, p[1:])
		}
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = pick(x, p[1:])
		}
		return out
	}
	return absent
}

// drop returns v without the value at p. v stays as it is.
func drop(v any, p []string) any {
	switch x := v.(type) {
	case map[string]any:
		if len(p) == 0 {
			break
		}
		y, ok := x[p[0]]
		if !ok {
			break
		}
		x = maps.Clone(x)
		if len(p) == 1 {
			delete(x, p[0])
		} else {
			x[p[0]] = drop(y, p[1:])
		}
		return x
	case []any:
		if len(p) == 0 {
			break
		}
		if len(p) == 1 { // all elements
			return []any{}
		}
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = drop(y, p[1:])
		}
		return out
	}
	return v
}

// LoadChange compares two profiles of an NF. only is true if nothing but loads
// and their times differ; most is then the largest difference of a load.
func LoadChange(old, new *Profile) (only bool, most int) {
	strip := func(p *Profile) any {
		m := maps.Clone(p.doc)
		delete(m, "load")
		delete(m, "loadTimeStamp")
		services := make(map[string]any, len(p.Services))
		for _, s := range p.Services {
			services[s.ID] = drop(drop(s.doc, []string{"load"}), []string{"loadTimeStamp"})
		}
		delete(m, "nfServices")
		delete(m, "nfServiceList")
		m["nfServiceList"] = services
		return m
	}
	if !jsondoc.Equal(strip(old), strip(new)) {
		return false, 0
	}
	diff := func(a, b *int) {
		switch {
		case a == nil && b == nil:
		case a == nil || b == nil:
			most = 100
		default:
			most = max(most, *a-*b, *b-*a)
		}
	}
	diff(old.Rating.Load, new.Rating.Load)
	loads := map[string]*int{}
	for _, s := range old.Services {
		loads[s.ID] = s.Rating.Load
	}
	for _, s := range new.Services {
		diff(loads[s.ID], s.Rating.Load)
	}
	return true, most
}

// ParseValidity reads the PATCH of a subscription: "a "replace" operation on the
// "validityTime" attribute [...]; no other attribute of the resource shall be
// updated" (§5.2.2.5.6). The error is a *sbi.Problem.
func ParseValidity(b []byte) (time.Time, error) {
	ops, err := jsondoc.ParsePatch(b, jsondoc.Limits{MaxDepth: 2, MaxOps: 1})
	if err != nil {
		return time.Time{}, malformed(err)
	}
	if ops[0].Path != "/validityTime" || ops[0].Op != "replace" {
		return time.Time{}, &sbi.Problem{Status: http.StatusForbidden, Cause: "MODIFICATION_NOT_ALLOWED",
			Detail: "only validityTime can be replaced", InvalidParams: []sbi.InvalidParam{{Param: ops[0].Path}}}
	}
	c := &check{what: "the validity time"}
	t := dateTime(at{c, "/validityTime", true}, ops[0].Value())
	return t, c.problem()
}
