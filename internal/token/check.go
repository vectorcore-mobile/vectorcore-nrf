package token

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
)

// OwnProfile describes the NRF as a producer, for tokens for its own services. It
// is not in a discovery.
func OwnProfile(id string, plmns []profile.PLMN, l profile.Limits) (*profile.Profile, error) {
	var services, list []any
	for _, name := range []string{"nnrf-nfm", "nnrf-disc"} {
		services = append(services, map[string]any{"serviceInstanceId": name, "serviceName": name, "scheme": "http", "nfServiceStatus": "REGISTERED",
			"versions": []any{map[string]any{"apiVersionInUri": "v1", "apiFullVersion": "1.0.0"}}})
	}
	for _, p := range plmns {
		list = append(list, map[string]any{"mcc": p.MCC, "mnc": p.MNC})
	}
	b, err := json.Marshal(map[string]any{"nfInstanceId": id, "nfType": "NRF", "nfStatus": "REGISTERED", "fqdn": "nrf.invalid", "plmnList": list, "nfServices": services})
	if err != nil {
		return nil, err
	}
	l.MaxServices = max(l.MaxServices, len(services))
	return profile.Parse(b, l)
}

// Protect checks the tokens that come with requests to an API of ours. TS 29.500
// §6.7.3: "If an NF service (i.e. API) receives an OAuth 2.0 access token in the
// "Authorization" HTTP request header field, the NF service shall validate the
// access token, its expiry and its access scope". A request without one is let in:
// that is "based on local configuration", and in TS 33.501 §13.3.1.3 the token "is
// optional" for the NRF.
func (s *Service) Protect(a sbi.API) sbi.API {
	a.Routes = slices.Clone(a.Routes)
	for i, r := range a.Routes {
		a.Routes[i].Handler = func(w http.ResponseWriter, q *http.Request) {
			if why, status := s.check(q, a.Name); why != "" {
				s.deny(w, q, a, status, why)
				return
			}
			r.Handler(w, q)
		}
	}
	return a
}

// check returns why the token of a request is not good, or "", and the status.
func (s *Service) check(r *http.Request, api string) (why string, status int) {
	h := r.Header.Values("Authorization")
	if len(h) == 0 {
		return "", 0
	}
	scheme, token, _ := strings.Cut(h[0], " ")
	if len(h) > 1 || !strings.EqualFold(scheme, "Bearer") {
		return "not one Bearer token", http.StatusUnauthorized
	}
	if s.Key == nil {
		return "this NRF has no key for access tokens", http.StatusUnauthorized
	}
	c, ok := s.Key.verify(strings.TrimLeft(token, " "))
	switch {
	case !ok:
		return "the token is not of this NRF", http.StatusUnauthorized
	case time.Now().Unix() >= c.Expires: // RFC 7519 §4.1.4: "on or after"
		return "the token has expired", http.StatusUnauthorized
	case !c.isFor("NRF", s.Issuer):
		return "the token is for another NF", http.StatusUnauthorized
	case sbi.PeerOf(r).Refuses(c.Subject, "") != "":
		return "the token is of another NF than the certificate", http.StatusUnauthorized
	case !slices.Contains(strings.Fields(c.Scope), api):
		return "the token does not have the scope", http.StatusForbidden
	}
	return "", 0
}

// deny answers as TS 29.500 §6.7.3 says.
func (s *Service) deny(w http.ResponseWriter, r *http.Request, a sbi.API, status int, why string) {
	s.Log.Warn("request with a bad access token refused", "why", why, "method", r.Method, "path", logs.Clip(r.URL.Path), "from", r.RemoteAddr)
	challenge := fmt.Sprintf(`Bearer realm="%s/%s/%s", error=`, s.APIRoot, a.Name, a.Version)
	if status == http.StatusForbidden {
		challenge += fmt.Sprintf(`"insufficient_scope", scope="%s"`, a.Name)
	} else {
		challenge += `"invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
	sbi.WriteProblem(w, sbi.Problem{Status: status, Detail: why})
}

// claims are those of a token that check needs (§6.3.5.2.4).
type claims struct {
	Subject  string `json:"sub"`
	Audience any    `json:"aud"`
	Scope    string `json:"scope"`
	Expires  int64  `json:"exp"`
}

// isFor: the audience is an NF type or an array of instance IDs (§6.3.5.4.1).
func (c *claims) isFor(nfType, id string) bool {
	if l, ok := c.Audience.([]any); ok {
		return slices.ContainsFunc(l, func(x any) bool { v, _ := x.(string); return strings.EqualFold(v, id) })
	}
	return c.Audience == nfType
}

// verify returns the claims of a token of ours. Its header must be the very one we
// write, so that nothing in it has to be read before the signature is checked: not
// another algorithm either.
func (k *Key) verify(token string) (*claims, bool) {
	rest, ok := strings.CutPrefix(token, k.header+".")
	payload, signature, ok2 := strings.Cut(rest, ".")
	sig, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if !ok || !ok2 || err != nil || len(sig) != 64 { // RFC 7518 §3.4
		return nil, false
	}
	sum := sha256.Sum256([]byte(k.header + "." + payload))
	if !ecdsa.Verify(&k.private.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	c := new(claims)
	if err != nil || json.Unmarshal(b, c) != nil {
		return nil, false
	}
	return c, true
}
