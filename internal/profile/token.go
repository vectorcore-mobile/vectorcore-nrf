package profile

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"vectorcore-nrf/internal/jsondoc"
)

// TokenRequest is a checked AccessTokenReq (TS 29.510 §6.3.5.2.2).
type TokenRequest struct {
	ID       string // of the consumer, in lower case
	TargetID string // for a specific NF, in lower case, or ""
	Target   string // NF type of the producer, or "" with a TargetID
	SourceID string // the NF for which a DCCF asks, in lower case, or ""
	Scopes   []string

	nfType            string
	fqdn              string
	plmns, snpns      []PLMN
	snssais           []SNSSAI
	plmn, snpn        *PLMN // of the producer
	targetSNSSAIs     []SNSSAI
	targetSNSSAIDocs  []any
	nsis              []string
	setID, serviceSet string
}

// TokenError is a refusal. Code is of RFC 6749 §5.2, Why is for the operator only.
type TokenError struct{ Code, Description, Why string }

func (e *TokenError) Error() string { return e.Code + ": " + e.Description }

func invalidRequest(text string) *TokenError {
	return &TokenError{Code: "invalid_request", Description: text}
}

// maxScopes bounds the scopes of one request. It is our limit.
const maxScopes = 100

// scopePattern is that of scope in table 6.3.5.2.2-1.
var scopePattern = regexp.MustCompile(`^[a-zA-Z0-9_:-]+( [a-zA-Z0-9_:-]+)*$`)

// inJSON reads a parameter that is an object or array: "JSON-encoded structured
// input parameters" (§6.3.5.2.2).
func inJSON[T any](a at, raw string, read reader[T]) (out T) {
	v, err := jsondoc.Decode([]byte(raw), 8)
	if err != nil {
		a.bad("must be JSON")
		return out
	}
	if l, ok := v.([]any); ok && len(l) > maxItems {
		a.bad("may have %d elements here", maxItems)
		return out
	}
	return read(a, v)
}

// tokenParams are the parameters of table 6.3.5.2.2-1 but for grant_type and scope.
var tokenParams = map[string]func(t *TokenRequest, a at, v string){
	"nfInstanceId":         func(t *TokenRequest, a at, v string) { t.ID = strings.ToLower(uuid4(a, v)) },
	"nfType":               func(t *TokenRequest, a at, v string) { t.nfType = v },
	"targetNfType":         func(t *TokenRequest, a at, v string) { t.Target = v },
	"targetNfInstanceId":   func(t *TokenRequest, a at, v string) { t.TargetID = strings.ToLower(uuid4(a, v)) },
	"sourceNfInstanceId":   func(t *TokenRequest, a at, v string) { t.SourceID = strings.ToLower(uuid4(a, v)) },
	"requesterFqdn":        func(t *TokenRequest, a at, v string) { t.fqdn = fqdn(a, v) },
	"requesterPlmn":        func(t *TokenRequest, a at, v string) { t.plmns = append(t.plmns, inJSON(a, v, readPLMN)) },
	"requesterPlmnList":    func(t *TokenRequest, a at, v string) { t.plmns = append(t.plmns, inJSON(a, v, list(readPLMN))...) },
	"requesterSnpnList":    func(t *TokenRequest, a at, v string) { t.snpns = inJSON(a, v, list(readSNPN)) },
	"requesterSnssaiList":  func(t *TokenRequest, a at, v string) { t.snssais = inJSON(a, v, list(readSNSSAI)) },
	"targetPlmn":           func(t *TokenRequest, a at, v string) { p := inJSON(a, v, readPLMN); t.plmn = &p },
	"targetSnpn":           func(t *TokenRequest, a at, v string) { p := inJSON(a, v, readSNPN); t.snpn = &p },
	"targetNfSetId":        func(t *TokenRequest, a at, v string) { t.setID = v },
	"targetNfServiceSetId": func(t *TokenRequest, a at, v string) { t.serviceSet = v },
	"targetSnssaiList": func(t *TokenRequest, a at, v string) {
		t.targetSNSSAIs = inJSON(a, v, func(a at, v any) []SNSSAI {
			t.targetSNSSAIDocs, _ = v.([]any)
			return list(readSNSSAI)(a, v)
		})
	},
	"hnrfAccessTokenUri": func(_ *TokenRequest, a at, _ string) {
		// It names the NRF of the home PLMN that has to make the token. A token of ours
		// would be of no use there.
		a.bad("is not supported: tokens of another PLMN")
	},
}

// ParseTokenRequest reads a body in application/x-www-form-urlencoded.
func ParseTokenRequest(body string) (*TokenRequest, *TokenError) {
	t, seen := &TokenRequest{}, map[string]string{}
	for pair := range strings.SplitSeq(body, "&") {
		k, v, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(k)
		value, err2 := url.QueryUnescape(v)
		if err != nil || err2 != nil {
			return nil, invalidRequest("the body has a wrong percent-encoding")
		}
		if value == "" { // RFC 6749 §3.2: "as if they were omitted from the request"
			continue
		}
		read := tokenParams[name]
		switch {
		case name == "targetNsiList": // "style: form, explode: true": once for each
			if t.nsis = append(t.nsis, value); len(t.nsis) > maxItems {
				return nil, invalidRequest("targetNsiList has too many elements")
			}
			continue
		case read == nil && name != "grant_type" && name != "scope": // §3.2: "MUST ignore unrecognized request parameters"
			continue
		case seen[name] != "": // "MUST NOT be included more than once"
			return nil, invalidRequest(name + " is there more than once")
		}
		seen[name] = value
		if read != nil {
			c := &check{}
			if read(t, at{c, "", false}, value); c.cause != "" {
				return nil, invalidRequest(name + strings.TrimSuffix(" "+c.params[0].Param, " ") + " " + c.params[0].Reason)
			}
		}
	}
	switch g := seen["grant_type"]; {
	case g == "":
		return nil, invalidRequest("grant_type is missing")
	case g != "client_credentials":
		return nil, &TokenError{Code: "unsupported_grant_type", Description: "grant_type must be client_credentials"}
	case t.ID == "":
		return nil, invalidRequest("nfInstanceId is missing")
	case t.TargetID == "" && (t.nfType == "" || t.Target == ""):
		// "shall be included when the access token request is for an NF type".
		return nil, invalidRequest("nfType and targetNfType are needed without targetNfInstanceId")
	case seen["requesterPlmn"] != "" && seen["requesterPlmnList"] != "": // NOTE 4
		return nil, invalidRequest("requesterPlmn and requesterPlmnList are both there")
	case !scopePattern.MatchString(seen["scope"]):
		// Also if it is missing: RFC 6749 §3.3, "fail the request indicating an invalid
		// scope". NOTE 2: "it is mandatory for 3GPP".
		return nil, &TokenError{Code: "invalid_scope", Description: "scope is missing or not a list of names separated by single spaces"}
	}
	for s := range strings.SplitSeq(seen["scope"], " ") {
		if !slices.Contains(t.Scopes, s) {
			t.Scopes = append(t.Scopes, s)
		}
		if len(t.Scopes) > maxScopes {
			return nil, &TokenError{Code: "invalid_scope", Description: "scope has too many names"}
		}
	}
	return t, nil
}

// requester compares what the consumer tells of itself with its NF profile and
// returns it for the rules of the producers. TS 33.501 §13.4.1.1.2: "The NRF may
// verify that the input parameters (e.g., NF type) in the access token request
// match with [...] those in the NF profile of the NF Service Consumer."
// TS 29.510 §5.4.2.2.1: otherwise "invalid_client".
func (t *TokenRequest) requester(p *Profile) (*Requester, *TokenError) {
	differs := func(name string) (*Requester, *TokenError) {
		return nil, &TokenError{Code: "invalid_client", Description: name + " is not that of the registered NF", Why: name}
	}
	r := asRequester(p)
	outside := func(have []PLMN) func(PLMN) bool {
		return func(x PLMN) bool { return !slices.Contains(have, x) }
	}
	switch {
	case t.nfType != "" && t.nfType != p.Type:
		return differs("nfType")
	case t.fqdn != "" && p.FQDN != "" && !strings.EqualFold(strings.TrimSuffix(t.fqdn, "."), strings.TrimSuffix(p.FQDN, ".")):
		return differs("requesterFqdn")
	case slices.ContainsFunc(t.plmns, outside(p.PLMNs)):
		return differs("requesterPlmn")
	case slices.ContainsFunc(t.snpns, outside(p.SNPNs)):
		return differs("requesterSnpnList")
	case slices.ContainsFunc(t.snssais, func(x SNSSAI) bool { return !p.supports(x) }):
		return differs("requesterSnssaiList")
	}
	if r.FQDN == "" {
		r.FQDN = t.fqdn
	}
	if t.plmns != nil || t.snpns != nil {
		r.PLMNs, r.SNPNs = t.plmns, t.snpns
	}
	if t.snssais != nil {
		r.SNSSAIs, r.PerPLMN = t.snssais, nil
	}
	return r, nil
}

func asRequester(p *Profile) *Requester {
	return &Requester{ID: p.ID, NFType: p.Type, FQDN: p.FQDN, SNSSAIs: p.SNSSAIs, PerPLMN: p.PerPLMN, PLMNs: p.PLMNs, SNPNs: p.SNPNs}
}

// Grant decides about a request. consumer is the NF with t.ID; source is the one
// with t.SourceID, or nil if there is none. It returns the claims (§6.3.5.2.4)
// but for iss and exp, and what was granted.
func (t *TokenRequest) Grant(all []*Profile, consumer, source *Profile) (claims map[string]any, scopes []string, refused *TokenError) {
	r, refused := t.requester(consumer)
	if refused != nil {
		return nil, nil, refused
	}
	requesters := []*Requester{r}
	if t.SourceID != "" {
		// "if it is an access token request from the DCCF [...] on behalf of the source
		// NF". TS 33.501 §X.2 step 8: "The NRF shall check whether the DCCF and the NF
		// Service Consumer (e.g. NWDAF) are allowed to access the service".
		if consumer.Type != "DCCF" {
			return nil, nil, invalidRequest("sourceNfInstanceId is for a DCCF")
		}
		requesters = append(requesters, asRequester(source))
	}

	granted, why := map[string]bool{}, "no such NF"
	var producers []*Profile
	for _, p := range all {
		if t.TargetID != "" && p.ID != t.TargetID || t.Target != "" && p.Type != t.Target {
			continue
		}
		if w := t.unfit(p); w != "" {
			why = w
			continue
		}
		some := false
		for i := range p.Services {
			s := &p.Services[i]
			if t.serviceSet != "" && !slices.ContainsFunc(s.SetIDs, func(x string) bool { return strings.EqualFold(x, t.serviceSet) }) {
				why = "targetNfServiceSetId"
				continue
			}
			for _, x := range t.Scopes {
				if w := p.mayUse(s, x, requesters); w == "" {
					granted[x], some = true, true
				} else if why == "no such NF" || why == "scope" {
					why = w
				}
			}
		}
		if some {
			producers = append(producers, p)
		} else if why == "no such NF" {
			why = "scope"
		}
	}
	for _, x := range t.Scopes {
		if granted[x] {
			scopes = append(scopes, x)
		}
	}
	if scopes == nil {
		// §6.3.5.2.2 NOTE 3: "should be rejected if the requester NF is not allowed to
		// access the target NF". The answer is the same if there is no such NF, and so
		// does not tell.
		return nil, nil, &TokenError{Code: "invalid_scope", Description: "no NF offers this to the requester", Why: why}
	}
	return t.claims(consumer, source, producers, scopes), scopes, nil
}

// unfit names the parameter because of which an NF is not the producer meant.
// Its status does not count: a token says who may, not who is there.
func (t *TokenRequest) unfit(p *Profile) string {
	switch {
	case t.plmn != nil && !slices.Contains(p.PLMNs, *t.plmn):
		return "targetPlmn"
	case t.snpn != nil && !slices.Contains(p.SNPNs, *t.snpn):
		return "targetSnpn"
	case t.setID != "" && !slices.ContainsFunc(p.SetIDs, func(x string) bool { return strings.EqualFold(x, t.setID) }):
		return "targetNfSetId"
	case t.targetSNSSAIs != nil && !slices.ContainsFunc(t.targetSNSSAIs, p.supports):
		return "targetSnssaiList"
	case t.nsis != nil && p.NSIs != nil && !overlap(t.nsis, p.NSIs):
		return "targetNsiList"
	}
	return ""
}

// mayUse tells if a service grants the scope to all of rs, or why not.
func (p *Profile) mayUse(s *Service, scope string, rs []*Requester) string {
	for _, r := range rs {
		if w := p.refusal(r, s); w != "" {
			return w
		}
		if w := s.scopeFor(r, scope); w != "" {
			return w
		}
	}
	return ""
}

// scopeFor is §6.1.6.2.3 NOTE 11. Without the two maps "the NRF should grant
// access tokens for the service-level scope only", which is the name of the
// service. With one, "any NF type or NF instance not listed in these IEs is
// disallowed", and the listed ones have only the scopes in it.
func (s *Service) scopeFor(r *Requester, scope string) string {
	if s.TypeScopes == nil && s.InstanceScopes == nil {
		if scope == s.Name {
			return ""
		}
		return "scope"
	}
	if slices.Contains(s.TypeScopes[r.NFType], scope) || slices.Contains(s.InstanceScopes[r.ID], scope) {
		return ""
	}
	if scope == s.Name {
		return "allowedOperationsPerNfType"
	}
	return "scope"
}

func (t *TokenRequest) claims(consumer, source *Profile, producers []*Profile, scopes []string) map[string]any {
	// "The subject value" is "a case-sensitive string" (RFC 7519 §4.1.2): the ID as
	// the NF writes it.
	id := func(p *Profile) string { s, _ := p.doc["nfInstanceId"].(string); return s }
	c := map[string]any{"sub": id(consumer), "scope": strings.Join(scopes, " "), "aud": t.Target}
	if t.TargetID != "" { // §6.3.5.4.1: an array
		c["aud"] = []string{id(producers[0])}
	} else if t.setID != "" { // "if the audience contains an NF type"
		c["producerNfSetId"] = t.setID
	}
	if source != nil {
		c["sourceNfInstanceId"] = id(source)
	}
	plmn := func(name string, p PLMN) {
		m := map[string]string{"mcc": p.MCC, "mnc": p.MNC}
		if p.NID != "" {
			m["nid"] = p.NID
		}
		c[name] = m
	}
	// What the request names is in the token too, so that it is good for no more than
	// was asked for.
	if len(t.plmns) == 1 {
		plmn("consumerPlmnId", t.plmns[0])
	}
	if len(t.snpns) == 1 {
		plmn("consumerSnpnId", t.snpns[0])
	}
	if t.plmn != nil {
		plmn("producerPlmnId", *t.plmn)
	}
	if t.snpn != nil {
		plmn("producerSnpnId", *t.snpn)
	}
	if t.serviceSet != "" {
		c["producerNfServiceSetId"] = t.serviceSet
	}
	// Of the slices only those that a producer has.
	var slicesOf []any
	for i, x := range t.targetSNSSAIs {
		if slices.ContainsFunc(producers, func(p *Profile) bool { return p.supports(x) }) {
			slicesOf = append(slicesOf, t.targetSNSSAIDocs[i])
		}
	}
	if slicesOf != nil {
		c["producerSnssaiList"] = slicesOf
	}
	var nsis []string
	for _, x := range t.nsis {
		if slices.ContainsFunc(producers, func(p *Profile) bool { return p.NSIs == nil || slices.Contains(p.NSIs, x) }) {
			nsis = append(nsis, x)
		}
	}
	if nsis != nil {
		c["producerNsiList"] = nsis
	}
	return c
}
