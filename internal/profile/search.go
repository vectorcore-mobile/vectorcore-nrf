package profile

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/sbi"
)

// Search is a checked discovery query (TS 29.510 table 6.2.3.2.3.1-1). It never
// changes.
type Search struct {
	Target     string // NF type
	Requester  Requester
	ServiceMap bool // the requester takes nfServiceList: §6.2.9
	GUAMI      *GUAMI
	Limit      int // 0 is none
	MaxPayload int // octets

	Preferences []Preference // the most important first

	// Ignored are the parameters that are there but that we do not support, or not
	// for this type of NF: they "shall" be ignored (§5.3.2.2.2).
	Ignored []string

	foreign bool // the requester told only PLMNs that are not ours
	own     []PLMN

	id, fqdn       string
	services       []string
	features       []string // for each of services, or nil
	plmns          []PLMN
	snpn           *PLMN
	snssais        []SNSSAI
	perPLMN        []PLMNSNSSAIs
	nsis           []string
	dnn            string
	tai            *TAI
	accessType     string
	region, set    string // of an AMF
	supi, gpsi     string
	group          string // external
	routing        string
	dataSet        string
	groups         []string
	setID          string
	serviceSetID   string
	scopes         []string
	scpDomains     []string
	notIDs         []string
	notSets        []string
	notServiceSets []string
	notServices    []serviceInstance

	conds                []cond // for one entry of the xxxInfo
	dnais, pduTypes      []string
	ipv4Index, ipv6Index string
	redundant            *bool
	storage              string
	n1Class, n2Class     string
	areaSession          *int
	precedence           []string
}

type serviceInstance struct{ id, nf, set string }

const (
	// maxItems bounds each array in a query. It is our limit.
	maxItems = 100
	// "Default: 124. Maximum: 2000 (i.e. 2 Mo)", in kilo octets. For
	// max-payload-size-ext there is no maximum: 2000 is ours there.
	defaultPayload, maxPayload = 124, 2000
)

// param is a query parameter we support.
type param struct {
	read  func(s *Search, a at, raw string)
	cond  func(a at, raw string) test
	pref  func(a at, raw string) func(*Search, *Profile) bool
	types []string // of the target; nil for all
}

// scalar reads a parameter that is a string.
func scalar(read reader[string], to func(*Search) *string) func(*Search, at, string) {
	return func(s *Search, a at, raw string) { *to(s) = read(a, decoded(a, raw)) }
}

// array reads an array of strings. The comma between two is not percent-encoded,
// one inside a string is (TS 29.501 §5.3.13).
func array(read reader[string], to func(*Search) *[]string) func(*Search, at, string) {
	return func(s *Search, a at, raw string) {
		var items []any
		for i := range strings.SplitSeq(raw, ",") {
			items = append(items, decoded(a, i))
		}
		*to(s) = few(a, list(read)(a, items))
	}
}

// structured reads an object, or an array of objects, in JSON.
func structured[T any](read reader[T], to func(*Search) *T) func(*Search, at, string) {
	return func(s *Search, a at, raw string) {
		v, err := jsondoc.Decode([]byte(decoded(a, raw)), 8)
		if err != nil {
			a.bad("must be JSON")
			return
		}
		if l, ok := v.([]any); ok {
			few(a, l)
		}
		*to(s) = read(a, v)
	}
}

func few[T any](a at, l []T) []T {
	if len(l) > maxItems {
		a.bad("may have %d elements here", maxItems)
		return nil
	}
	return l
}

// decoded: a space may be "+" (TS 29.500 §5.2.10.2).
func decoded(a at, raw string) string {
	s, err := url.QueryUnescape(raw)
	if err != nil {
		a.bad("has a wrong percent-encoding")
	}
	return s
}

func number(s *Search, a at, raw string, hi int) int {
	n, err := strconv.ParseUint(decoded(a, raw), 10, 31)
	if err != nil || n == 0 || hi > 0 && int(n) > hi {
		a.bad("must be an integer from 1")
	}
	return int(n)
}

func natural(a at, raw string, hi int) int {
	n, err := strconv.ParseUint(decoded(a, raw), 10, 31)
	if err != nil || int(n) > hi {
		a.bad("must be an integer from 0 to %d", hi)
	}
	return int(n)
}

func itoa(n int) string { return strconv.Itoa(n) }

func pointerTo[T any](read reader[T]) reader[*T] {
	return func(a at, v any) *T { t := read(a, v); return &t }
}

func readServiceInstance(a at, v any) (s serviceInstance) {
	if o, ok := readObject(a, v); ok { // §6.2.6.2.12
		s = serviceInstance{required(o, "serviceInstanceId", text), strings.ToLower(optional(o, "nfInstanceId", uuid4)), optional(o, "nfServiceSetId", text)}
		if s.nf == "" && s.set == "" {
			a.bad("needs nfInstanceId or nfServiceSetId")
		}
	}
	return s
}

var users = []string{"UDM", "UDR", "AUSF", "PCF"}

var params = map[string]param{
	"target-nf-type":           {read: scalar(text, func(s *Search) *string { return &s.Target })},
	"requester-nf-type":        {read: scalar(text, func(s *Search) *string { return &s.Requester.NFType })},
	"requester-nf-instance-id": {read: scalar(uuid4, func(s *Search) *string { return &s.Requester.ID })},
	"requester-nf-instance-fqdn": {
		read: scalar(fqdn, func(s *Search) *string { return &s.Requester.FQDN })},
	"requester-plmn-list": {read: structured(list(readPLMN), func(s *Search) *[]PLMN { return &s.Requester.PLMNs })},
	"requester-snpn-list": {read: structured(list(readSNPN), func(s *Search) *[]PLMN { return &s.Requester.SNPNs })},
	"requester-snssais":   {read: structured(list(readSNSSAI), func(s *Search) *[]SNSSAI { return &s.Requester.SNSSAIs })},
	"requester-plmn-specific-snssai-list": {
		read: structured(list(readPLMNSNSSAIs), func(s *Search) *[]PLMNSNSSAIs { return &s.Requester.PerPLMN })},
	"requester-features": {read: func(s *Search, a at, raw string) {
		s.ServiceMap = supports(features(a, decoded(a, raw)), "20") // feature 6
	}},

	"service-names": {read: array(text, func(s *Search) *[]string { return &s.services })},
	"supported-features": {read: func(s *Search, a at, raw string) {
		if s.features == nil { // required-features says it better
			s.features = []string{features(a, decoded(a, raw))}
		}
	}},
	"required-features":     {read: array(features, func(s *Search) *[]string { return &s.features })},
	"target-nf-instance-id": {read: scalar(uuid4, func(s *Search) *string { return &s.id })},
	"target-nf-fqdn":        {read: scalar(fqdn, func(s *Search) *string { return &s.fqdn })},
	"target-plmn-list":      {read: structured(list(readPLMN), func(s *Search) *[]PLMN { return &s.plmns })},
	"target-snpn":           {read: structured(pointerTo(readSNPN), func(s *Search) **PLMN { return &s.snpn })},
	"snssais":               {read: structured(list(readSNSSAI), func(s *Search) *[]SNSSAI { return &s.snssais })},
	"plmn-specific-snssai-list": {
		read: structured(list(readPLMNSNSSAIs), func(s *Search) *[]PLMNSNSSAIs { return &s.perPLMN })},
	"nsi-list": {read: array(text, func(s *Search) *[]string { return &s.nsis })},
	"dnn":      {read: scalar(text, func(s *Search) *string { return &s.dnn }), types: []string{"SMF", "PCF", "BSF", "PCSCF", "UPF", "EASDF", "TSCTSF", "MB_UPF", "MB_SMF"}},
	"tai": {read: structured(pointerTo(readTAI), func(s *Search) **TAI { return &s.tai }),
		types: []string{"AMF", "SMF", "UPF", "NEF", "NWDAF", "DCCF", "MFAF", "LMF", "NSACF", "MB_SMF", "MB_UPF"}},
	"access-type":              {read: scalar(text, func(s *Search) *string { return &s.accessType }), types: []string{"SMF"}},
	"amf-region-id":            {read: scalar(amfRegionID, func(s *Search) *string { return &s.region }), types: []string{"AMF"}},
	"amf-set-id":               {read: scalar(amfSetID, func(s *Search) *string { return &s.set }), types: []string{"AMF"}},
	"guami":                    {read: structured(pointerTo(readGUAMI), func(s *Search) **GUAMI { return &s.GUAMI }), types: []string{"AMF"}},
	"supi":                     {read: scalar(text, func(s *Search) *string { return &s.supi }), types: append([]string{"CHF", "BSF", "TSCTSF", "NSSAAF", "UDSF"}, users...)},
	"gpsi":                     {read: scalar(text, func(s *Search) *string { return &s.gpsi }), types: []string{"UDM", "UDR", "PCF", "CHF", "BSF", "TSCTSF"}},
	"external-group-identity":  {read: scalar(text, func(s *Search) *string { return &s.group }), types: []string{"UDM", "UDR", "HSS", "TSCTSF"}},
	"routing-indicator":        {read: scalar(routingInd, func(s *Search) *string { return &s.routing }), types: []string{"UDM", "AUSF"}},
	"data-set":                 {read: scalar(text, func(s *Search) *string { return &s.dataSet }), types: []string{"UDR"}},
	"group-id-list":            {read: array(text, func(s *Search) *[]string { return &s.groups }), types: append([]string{"HSS", "CHF", "BSF"}, users...)},
	"target-nf-set-id":         {read: scalar(text, func(s *Search) *string { return &s.setID })},
	"target-nf-service-set-id": {read: scalar(text, func(s *Search) *string { return &s.serviceSetID })},
	"serving-scope":            {read: array(text, func(s *Search) *[]string { return &s.scopes })},
	"scp-domain-list":          {read: array(text, func(s *Search) *[]string { return &s.scpDomains })},

	"exclude-nfinst-list":       {read: array(uuid4, func(s *Search) *[]string { return &s.notIDs })},
	"exclude-nfset-list":        {read: array(text, func(s *Search) *[]string { return &s.notSets })},
	"exclude-nfserviceset-list": {read: array(text, func(s *Search) *[]string { return &s.notServiceSets })},
	"exclude-nfservinst-list": {
		read: structured(list(readServiceInstance), func(s *Search) *[]serviceInstance { return &s.notServices })},

	"limit": {read: func(s *Search, a at, raw string) { s.Limit = number(s, a, raw, 0) }},
	"max-payload-size": {read: func(s *Search, a at, raw string) {
		if n := number(s, a, raw, maxPayload); s.MaxPayload == 0 {
			s.MaxPayload = n
		}
	}},
	"max-payload-size-ext": {read: func(s *Search, a at, raw string) { s.MaxPayload = min(number(s, a, raw, 0), maxPayload) }},
}

// features reads SupportedFeatures (TS 29.571 §5.2.2).
func features(a at, v any) string {
	s, ok := v.(string)
	if !ok || strings.Trim(s, "0123456789abcdefABCDEF") != "" {
		a.bad("must be hexadecimal")
		return ""
	}
	return s
}

// supports tells if every feature of want is in have. The first feature is the
// lowest bit of the last digit.
func supports(have, want string) bool {
	for i := range len(want) {
		w, err := strconv.ParseUint(want[len(want)-1-i:len(want)-i], 16, 8)
		if err != nil {
			return false
		}
		h := uint64(0)
		if i < len(have) {
			if h, err = strconv.ParseUint(have[len(have)-1-i:len(have)-i], 16, 8); err != nil {
				return false
			}
		}
		if w&^h != 0 {
			return false
		}
	}
	return true
}

// ParseSearch reads the query of a discovery. own is the PLMNs of the NRF. The
// error is a *sbi.Problem.
func ParseSearch(query string, own []PLMN) (*Search, error) {
	raw := map[string]string{}
	c := &check{what: "the query"}
	bad := func(cause, name, reason string) { c.add(cause, "query: "+name, reason) }
	for pair := range strings.SplitSeq(query, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(k)
		if err != nil {
			return nil, malformed(fmt.Errorf("the query cannot be read"))
		}
		_, there := raw[name]
		if _, known := params[name]; there && known {
			bad("OPTIONAL_QUERY_PARAM_INCORRECT", name, "is there more than once")
		}
		raw[name] = v
	}
	// "A NRF not supporting Complex query expression shall reject" it.
	if _, ok := raw["complex-query"]; ok {
		return nil, &sbi.Problem{Status: 400, Cause: "INVALID_QUERY_PARAM", Detail: "complex-query is not supported",
			InvalidParams: []sbi.InvalidParam{{Param: "query: complex-query"}}}
	}
	s := &Search{own: own}
	names := slices.Sorted(maps.Keys(raw))
	for _, name := range []string{"requester-nf-type", "target-nf-type"} {
		if _, ok := raw[name]; !ok {
			bad("MANDATORY_QUERY_PARAM_MISSING", name, "is missing")
		}
	}
	if v, ok := raw["target-nf-type"]; ok {
		s.Target, _ = url.QueryUnescape(v)
	}
	for _, name := range names {
		p, ok := params[name]
		if !ok || p.types != nil && !slices.Contains(p.types, s.Target) {
			s.Ignored = append(s.Ignored, name)
			continue
		}
		one := &check{}
		where := at{one, "", false}
		if p.read != nil {
			p.read(s, where, raw[name])
		}
		if p.cond != nil {
			s.conds = append(s.conds, cond{name, p.cond(where, raw[name])})
		}
		if p.pref != nil {
			i := slices.IndexFunc(preferences, func(x Preference) bool { return x.Name == name })
			x := preferences[i]
			x.fits = p.pref(where, raw[name])
			s.Preferences = append(s.Preferences, x)
		}
		if one.cause != "" {
			cause := "OPTIONAL_QUERY_PARAM_INCORRECT"
			if name == "target-nf-type" || name == "requester-nf-type" {
				cause = "MANDATORY_QUERY_PARAM_INCORRECT"
			}
			bad(cause, name, strings.TrimSpace(one.params[0].Param+" "+one.params[0].Reason))
		}
	}
	if _, ok := raw["required-features"]; ok {
		if len(s.features) != len(s.services) { // "shall contain as many entries"
			bad("OPTIONAL_QUERY_PARAM_INCORRECT", "required-features", "must have one entry for each of service-names")
		}
	} else if len(s.services) != 1 { // supported-features "shall be ignored by the NRF otherwise"
		s.features = nil
	}
	if err := c.problem(); err != nil {
		return nil, err
	}
	for _, id := range []*string{&s.id, &s.Requester.ID, &s.region, &s.set} {
		*id = strings.ToLower(*id)
	}
	place := func(x Preference) int {
		return slices.IndexFunc(preferences, func(y Preference) bool { return x.Name == y.Name })
	}
	slices.SortFunc(s.Preferences, func(a, b Preference) int { return place(a) - place(b) })
	s.rank(s.precedence)
	if s.MaxPayload == 0 {
		s.MaxPayload = defaultPayload
	}
	s.MaxPayload *= 1000
	r := &s.Requester
	s.foreign = r.PLMNs != nil && !overlap(r.PLMNs, own)
	if s.foreign {
		r.FQDN = "" // requester-nf-instance-fqdn "shall be ignored"
	}
	if r.PLMNs == nil && r.SNPNs == nil {
		r.PLMNs = own
	}
	return s, nil
}

// Role says why an AMF is an answer to a query with a GUAMI (§6.1.6.2.11).
type Role int

const (
	Serving       Role = iota // it has the GUAMI
	BackupFailure             // it is the backup if the AMF with the GUAMI failed
	BackupRemoval             // or if that was removed as planned
)

// Has tells if the NF is an AMF with the GUAMI in this role.
func (p *Profile) Has(g GUAMI, r Role) bool {
	return anyOf(p.AMF, func(i AMFInfo) bool {
		return slices.Contains([][]GUAMI{i.GUAMIs, i.BackupFailure, i.BackupRemoval}[r], g)
	})
}

// Match is an NF that a search found.
type Match struct {
	Profile  *Profile
	services []*Service // those to return
}

// Match tells if an NF is an answer. If not, why is what does not fit, for an
// operator: the name of a parameter or of an attribute, such as "nfStatus" or
// "allowedNfTypes".
func (s *Search) Match(p *Profile, role Role) (m *Match, why string) {
	ids := func(list []string, id string) bool {
		return anyOf(list, func(x string) bool { return strings.EqualFold(x, id) })
	}
	all := func(want, have []string) bool {
		return !anyOf(want, func(x string) bool { return !slices.Contains(have, x) })
	}
	switch {
	case p.Type != s.Target:
		return nil, "target-nf-type"
	case p.Status != StatusRegistered: // "NF Instances [...] in REGISTERED status"
		return nil, "nfStatus"
	case s.id != "" && p.ID != s.id:
		return nil, "target-nf-instance-id"
	case ids(s.notIDs, p.ID):
		return nil, "exclude-nfinst-list"
	case s.fqdn != "" && !sameName(p.FQDN, s.fqdn):
		return nil, "target-nf-fqdn"
	case s.plmns != nil && !overlap(s.plmns, p.PLMNs):
		return nil, "target-plmn-list"
	case s.snpn != nil && !slices.Contains(p.SNPNs, *s.snpn):
		return nil, "target-snpn"
	case s.setID != "" && !ids(p.SetIDs, s.setID):
		return nil, "target-nf-set-id"
	case anyOf(s.notSets, func(x string) bool { return ids(p.SetIDs, x) }):
		return nil, "exclude-nfset-list"
	case s.nsis != nil && p.NSIs != nil && !overlap(s.nsis, p.NSIs): // without it "any NSI"
		return nil, "nsi-list"
	case !all(s.scopes, p.ServingScope): // "all the areas requested"
		return nil, "serving-scope"
	case !all(s.scpDomains, p.SCPDomains): // "all the SCP domains"
		return nil, "scp-domain-list"
	case s.groups != nil && !overlap(s.groups, p.groups()):
		return nil, "group-id-list"
	case s.GUAMI != nil && !p.Has(*s.GUAMI, role):
		return nil, "guami"
	case s.snssais != nil && len(p.SMF) == 0 && !p.hasSlices() && !s.serves(p.SNSSAIs, p.PerPLMN):
		return nil, "snssais"
	case s.perPLMN != nil && !servesInPLMN(s.perPLMN, p.SNSSAIs, p.PerPLMN, p.PLMNs):
		return nil, "plmn-specific-snssai-list"
	}
	if why = s.matchInfo(p, s.tai); why != "" {
		return nil, why
	}

	m = &Match{Profile: p}
	for i := range p.Services {
		x := &p.Services[i]
		if y := s.matchService(p, x); y == "" {
			m.services = append(m.services, x)
		} else if why == "" {
			why = y
		}
	}
	if len(m.services) > 0 {
		return m, ""
	}
	// Without services only if the query does not ask for one.
	switch {
	case s.services != nil && !anyOf(p.Services, func(x Service) bool { return slices.Contains(s.services, x.Name) }):
		return nil, "service-names"
	case s.services != nil || s.serviceSetID != "" && len(p.Services) > 0:
		return nil, why
	case s.serviceSetID != "":
		return nil, "target-nf-service-set-id"
	}
	if why = p.refusal(&s.Requester, nil); why != "" {
		return nil, why
	}
	return m, ""
}

// Refused tells for each service of an NF, in their order, why it is not
// returned, as Match does for the NF; "" if it is, provided that the NF is.
func (s *Search) Refused(p *Profile) []string {
	out := make([]string, len(p.Services))
	for i := range p.Services {
		out[i] = s.matchService(p, &p.Services[i])
	}
	return out
}

func (s *Search) matchService(p *Profile, x *Service) (why string) {
	set := func(id string) bool { return anyOf(x.SetIDs, func(y string) bool { return strings.EqualFold(id, y) }) }
	n := slices.Index(s.services, x.Name)
	switch {
	case s.services != nil && n < 0:
		return "service-names"
	case x.Status != StatusRegistered:
		return "nfServiceStatus"
	case s.serviceSetID != "" && !set(s.serviceSetID):
		return "target-nf-service-set-id"
	case anyOf(s.notServiceSets, set):
		return "exclude-nfserviceset-list"
	case anyOf(s.notServices, func(y serviceInstance) bool {
		return x.ID == y.id && (y.nf == "" || y.nf == p.ID) && (y.set == "" || set(y.set))
	}):
		return "exclude-nfservinst-list"
	case s.snssais != nil && (x.SNSSAIs != nil || x.PerPLMN != nil) && !s.serves(x.SNSSAIs, x.PerPLMN):
		return "snssais"
	case s.perPLMN != nil && (x.SNSSAIs != nil || x.PerPLMN != nil) && !servesInPLMN(s.perPLMN, x.SNSSAIs, x.PerPLMN, p.PLMNs):
		return "plmn-specific-snssai-list"
	}
	if why = p.refusal(&s.Requester, x); why != "" {
		return why
	}
	if s.features != nil {
		have, _ := x.doc.(map[string]any)["supportedFeatures"].(string)
		if !supports(have, s.features[n]) {
			return "required-features"
		}
	}
	return ""
}

// plain returns the SD, or "" for "no SD".
func plain(sd string) string {
	if sd == noSD {
		return ""
	}
	return sd
}

// has tells if the NF has the S-NSSAI q of a query: "if both the SST and SD
// components are identical (i.e. an S-NSSAI value where SD is absent, shall not
// be considered as matching an S-NSSAI where SD is present" (NOTE 10). An SD in a
// range, or any SD with wildcardSd, is one the NF has.
func (s SNSSAI) has(q SNSSAI) bool {
	if s.SST != q.SST {
		return false
	}
	return plain(s.SD) == plain(q.SD) || plain(q.SD) != "" && (s.WildcardSD ||
		anyOf(s.SDRanges, func(r SDRange) bool { return r.Start <= q.SD && q.SD <= r.End }))
}

func hasAny(have, want []SNSSAI) bool {
	return anyOf(have, func(x SNSSAI) bool { return anyOf(want, x.has) })
}

// serves: "snssais". The lists for each PLMN override the other one, and count
// for the PLMNs of target-plmn-list or else for those of the NRF.
func (s *Search) serves(list []SNSSAI, perPLMN []PLMNSNSSAIs) bool {
	if perPLMN != nil {
		plmns := s.plmns
		if plmns == nil {
			plmns = s.own
		}
		return anyOf(perPLMN, func(x PLMNSNSSAIs) bool {
			return slices.Contains(plmns, PLMN{MCC: x.PLMN.MCC, MNC: x.PLMN.MNC}) && hasAny(x.SNSSAIs, s.snssais)
		})
	}
	return list == nil || hasAny(list, s.snssais) // "the NF can serve any S-NSSAI"
}

func servesInPLMN(want []PLMNSNSSAIs, list []SNSSAI, perPLMN []PLMNSNSSAIs, plmns []PLMN) bool {
	return anyOf(want, func(w PLMNSNSSAIs) bool {
		if perPLMN != nil {
			return anyOf(perPLMN, func(x PLMNSNSSAIs) bool { return x.PLMN == w.PLMN && hasAny(x.SNSSAIs, w.SNSSAIs) })
		}
		return slices.Contains(plmns, w.PLMN) && (list == nil || hasAny(list, w.SNSSAIs))
	})
}

// matchInfo compares with the amfInfo, smfInfo, udmInfo and so on. One entry has
// to match everything. tai is given, as there can be a preferred one.
func (s *Search) matchInfo(p *Profile, tai *TAI) (why string) {
	switch p.Type {
	case "AMF":
		for _, i := range p.AMF {
			switch {
			case s.region != "" && s.region != i.RegionID:
				why = "amf-region-id"
			case s.set != "" && s.set != i.SetID:
				why = "amf-set-id"
			case !i.Area.has(tai, p):
				why = "tai"
			default:
				if why = s.unfit(&i.More, p); why == "" {
					return ""
				}
			}
		}
		if p.AMF == nil {
			if s.region != "" || s.set != "" {
				return "amf-set-id"
			}
			return s.unfit(&Info{}, p)
		}
	case "SMF":
		// Without an smfInfo it is "for any DNN, TAI and access type" (NOTE 8 of
		// §6.2.6.2.3), and the S-NSSAIs of the profile.
		for _, i := range p.SMF {
			switch {
			case !i.Area.has(tai, p):
				why = "tai"
			case s.accessType != "" && i.AccessTypes != nil && !slices.Contains(i.AccessTypes, s.accessType):
				why = "access-type"
			default:
				if why = s.matchSlices(i.Slices, nil, p); why == "" {
					why = s.unfit(&i.More, p)
				}
				if why == "" {
					return ""
				}
			}
		}
		if p.SMF == nil {
			return s.unfit(&Info{}, p)
		}
	case "UDM":
		return s.matchUsers(p, p.UDM)
	case "UDR":
		return s.matchUsers(p, p.UDR)
	case "AUSF":
		return s.matchUsers(p, p.AUSF)
	case "PCF":
		return s.matchUsers(p, p.PCF)
	default:
		for n := range p.Infos {
			if why = s.matchEntry(p, &p.Infos[n], tai); why == "" {
				return ""
			}
		}
		if p.Infos == nil {
			return s.matchEntry(p, &Info{}, tai)
		}
	}
	return why
}

// matchUsers: §6.1.6.2.6, .7, .8 and .20.
func (s *Search) matchUsers(p *Profile, infos []UserInfo) (why string) {
	if len(infos) == 0 {
		infos = []UserInfo{{}}
	}
	for _, i := range infos {
		// "If none of these parameters are provided", it serves any SUPI or GPSI
		// "managed by the PLMN of the [...] instance". With a groupId alone "the SUPIs
		// [...] served by this [...] instance is determined by the NRF": we cannot, so
		// it is not found by them.
		none := i.none()
		imsi, msisdn := numberOf(s.supi, "imsi-"), numberOf(s.gpsi, "msisdn-")
		switch {
		case s.supi != "" && !(none && managed(imsi, p)) && !inRanges(i.SUPIs, s.supi, imsi):
			why = "supi"
		case s.gpsi != "" && !none && !inRanges(i.GPSIs, s.gpsi, msisdn):
			why = "gpsi"
		case s.group != "" && !none && !inRanges(i.ExternalGroups, s.group, ""):
			why = "external-group-identity"
		case s.routing != "" && i.RoutingIndicators != nil && !slices.Contains(i.RoutingIndicators, s.routing):
			why = "routing-indicator" // "Each decimal digit [...] meaningful": TS 23.003 §2.2B
		case s.dataSet != "" && i.DataSets != nil && !slices.Contains(i.DataSets, s.dataSet):
			why = "data-set"
		case s.dnn != "" && i.DNNs != nil && !anyOf(i.DNNs, func(d string) bool { return matchDNN(s.dnn, d, p) }):
			why = "dnn"
		default:
			if why = s.unfit(&i.More, p); why == "" {
				return ""
			}
		}
	}
	return why
}

func (i *UserInfo) none() bool {
	return i.GroupID == "" && i.SUPIs == nil && i.GPSIs == nil && i.ExternalGroups == nil && !i.SharedData
}

// managed tells if an IMSI is of a PLMN of the NF. "" is another kind of SUPI,
// where we cannot tell.
func managed(imsi string, p *Profile) bool {
	of := func(x PLMN) bool { return strings.HasPrefix(imsi, x.MCC+x.MNC) }
	return imsi == "" || anyOf(p.PLMNs, of) || anyOf(p.SNPNs, of)
}

// has tells if an identity is in the range. digits is its number, or "" if it is
// not one. A pattern is for the whole string: "^imsi-12345678904[0-9]{4}$".
func (r Range) has(id, digits string) bool {
	if r.Pattern != nil {
		return r.Pattern.Match(id)
	}
	return len(digits) == len(r.Start) && len(digits) == len(r.End) && r.Start <= digits && digits <= r.End
}

func (a Area) has(t *TAI, p *Profile) bool {
	if t == nil {
		return true
	}
	if a.TAIs == nil && a.TAIRanges == nil { // "any TAI in the serving network"
		return slices.Contains(p.PLMNs, t.PLMN) || slices.Contains(p.SNPNs, t.PLMN)
	}
	return slices.Contains(a.TAIs, *t) || anyOf(a.TAIRanges, func(r TAIRange) bool {
		// A pattern may be written for either case.
		return r.PLMN == t.PLMN && anyOf(r.TACs, func(x Range) bool { return x.has(t.TAC, t.TAC) || x.has(strings.ToUpper(t.TAC), "") })
	})
}

// splitDNN separates the Operator Identifier "mnc<MNC>.mcc<MCC>.gprs" (TS 23.003
// §9.1.2), or "nid<NID>.mnc..." in an SNPN (§9A), in lower case.
func splitDNN(dnn string) (network, operator string) {
	dnn = strings.ToLower(dnn)
	l := strings.Split(dnn, ".")
	n := len(l) - 3
	if n < 1 || l[n+2] != "gprs" || !strings.HasPrefix(l[n+1], "mcc") || !strings.HasPrefix(l[n], "mnc") {
		return dnn, ""
	}
	if n > 1 && strings.HasPrefix(l[n-1], "nid") {
		n--
	}
	return strings.Join(l[:n], "."), strings.Join(l[n:], ".")
}

// matchDNN compares the DNN of a query with one of a profile: NOTE 11.
func matchDNN(query, have string, p *Profile) bool {
	qn, qo := splitDNN(query)
	hn, ho := splitDNN(have)
	if qn != hn {
		return false
	}
	operator := func(x PLMN) bool {
		s := fmt.Sprintf("mnc%03s.mcc%s.gprs", x.MNC, x.MCC)
		if x.NID != "" {
			s = "nid" + x.NID + "." + s
		}
		return s == qo
	}
	return qo == ho || qo == "" || ho == "" && (anyOf(p.PLMNs, operator) || anyOf(p.SNPNs, operator))
}

// View returns the profile for the answer (§6.2.6.2.3, §6.2.6.2.4).
func (s *Search) View(m *Match) map[string]any {
	p := m.Profile
	foreign := func(doc map[string]any) {
		if !s.foreign {
			return // interPlmnFqdn "shall be included" if it was registered
		}
		// NOTE 3: "the fqdn attribute value shall contain the interPlmnFqdn value".
		delete(doc, "fqdn")
		if v, ok := doc["interPlmnFqdn"]; ok {
			doc["fqdn"] = v
			delete(doc, "interPlmnFqdn")
		}
	}
	slicesOf := func(doc map[string]any, list []SNSSAI, perPLMN []PLMNSNSSAIs) {
		if s.snssais != nil {
			trim(doc, "sNssais", list, s.snssais)
		}
		if (s.snssais != nil || s.perPLMN != nil) && perPLMN != nil {
			s.trimPerPLMN(doc, perPLMN)
		}
	}
	doc := p.view(&s.Requester, m.services, s.ServiceMap, func(doc map[string]any, x *Service) {
		foreign(doc)
		slicesOf(doc, x.SNSSAIs, x.PerPLMN)
		// §6.2.6.2.4 NOTE 11: "the NRF shall set the oauth2Required attribute with the
		// PLMN specific values". The list is not in the type of this API.
		delete(doc, "perPlmnOauth2ReqList")
		if overlap(x.OAuth2, s.Requester.PLMNs) {
			doc["oauth2Required"] = true
		} else if overlap(x.NoOAuth2, s.Requester.PLMNs) {
			doc["oauth2Required"] = false
		}
	})
	foreign(doc)
	slicesOf(doc, p.SNSSAIs, p.PerPLMN)
	delete(doc, "heartBeatTimer") // these too
	delete(doc, "nrfInfo")
	return doc
}

// trim leaves the S-NSSAIs in the list that were asked for: "an interclause of
// the S-NSSAIs requested and the S-NSSAIs supported". It is for the lists of the
// NF and its services. An smfInfo stays whole: a consumer such as Open5GS keeps
// the profile and looks in it for other slices later.
func trim(doc map[string]any, name string, have, want []SNSSAI) {
	docs, _ := doc[name].([]any)
	var out []any
	for i, x := range have {
		if x.SDRanges == nil && !x.WildcardSD {
			if anyOf(want, x.has) {
				out = append(out, docs[i])
			}
			continue
		}
		for _, w := range want { // of a range, only what was asked for
			if x.has(w) {
				one := map[string]any{"sst": w.SST}
				if plain(w.SD) != "" {
					one["sd"] = w.SD
				}
				out = append(out, one)
			}
		}
	}
	delete(doc, name)
	if out != nil {
		doc[name] = out
	}
}

func (s *Search) trimPerPLMN(doc map[string]any, have []PLMNSNSSAIs) {
	docs, _ := doc["perPlmnSnssaiList"].([]any)
	var out []any
	for i, x := range have {
		want := slices.Clone(s.snssais)
		for _, w := range s.perPLMN {
			if w.PLMN == x.PLMN {
				want = append(want, w.SNSSAIs...)
			}
		}
		one := maps.Clone(docs[i].(map[string]any))
		if trim(one, "sNssaiList", x.SNSSAIs, want); one["sNssaiList"] != nil {
			out = append(out, one)
		}
	}
	delete(doc, "perPlmnSnssaiList")
	if out != nil {
		doc["perPlmnSnssaiList"] = out
	}
}
