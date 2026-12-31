// Package token is the access token service, Nnrf_AccessToken (TS 29.510 §5.4
// and §6.3): the NRF as OAuth 2.0 authorization server (TS 33.501 §13.4.1). Who
// gets which scope is decided in profile.TokenRequest.
package token

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

// Config sets up the service. Every field is required.
type Config struct {
	Key      *Key             // nil: there is no such service
	Issuer   string           // instance ID of the NRF
	APIRoot  string           // the start of our URIs, without "/" at the end
	Own      *profile.Profile // of the NRF, as the producer of its services
	Validity time.Duration
	Get      func(id string) (store.Instance, bool)
	All      func() []store.Instance
	Bodies   *sbi.Bodies
	Log      *slog.Logger
}

// Service is safe for concurrent use.
type Service struct {
	Config

	Issued, Refused atomic.Uint64 // since start

	mu     sync.Mutex
	warned map[string]bool // refusals we logged
}

// New makes the service.
func New(c Config) *Service { return &Service{Config: c, warned: map[string]bool{}} }

// API returns the token endpoint, {nrfApiRoot}/oauth2/token (§6.3.4.1).
func (s *Service) API() sbi.API {
	return sbi.API{Name: "oauth2", Version: "token", Routes: []sbi.Route{{Method: http.MethodPost, Handler: s.post}}}
}

// maxRequest is far more than a request needs. It is our limit.
const maxRequest = 64 << 10

// post is an Access Token Request (§5.4.2.2.1, §6.3.4.2).
func (s *Service) post(w http.ResponseWriter, r *http.Request) {
	// Tables 6.3.4.2.2-3 and -4.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	body, release, p := s.Bodies.Load(w, r, "application/x-www-form-urlencoded")
	if p == nil {
		defer release()
		if len(body) > maxRequest {
			p = &sbi.Problem{Status: http.StatusRequestEntityTooLarge, Detail: "the request is too large"}
		}
	}
	switch {
	case p == nil:
	case p.Status == http.StatusBadRequest: // ProblemDetails with 400 is only for an SCP or SEPP (table 6.3.4.2.2-2)
		s.refuse(w, nil, &profile.TokenError{Code: "invalid_request", Description: p.Detail})
		return
	default:
		s.Refused.Add(1)
		sbi.WriteProblem(w, *p)
		return
	}
	q, refused := profile.ParseTokenRequest(string(body))
	if refused != nil {
		s.refuse(w, q, refused)
		return
	}
	claims, scopes, refused := s.grant(q, sbi.PeerOf(r))
	if refused != nil {
		s.refuse(w, q, refused)
		return
	}
	seconds := int64(s.Validity / time.Second)
	claims["iss"], claims["exp"] = s.Issuer, time.Now().Unix()+seconds
	signed, err := s.Key.Sign(claims)
	if err != nil {
		s.Refused.Add(1)
		s.Log.Error("access token not signed", "err", err)
		sbi.WriteProblem(w, sbi.Problem{Status: http.StatusInternalServerError, Cause: "SYSTEM_FAILURE"})
		return
	}
	scope := strings.Join(scopes, " ")
	s.Issued.Add(1)
	s.Log.Debug("access token issued", "nf", q.ID, "target", logs.Clip(q.Target+q.TargetID), "scope", logs.Clip(scope))
	// §6.3.5.2.3. scope "shall be present if it is different than the scope included
	// in the access token request".
	answer(w, http.StatusOK, map[string]any{"access_token": signed, "token_type": "Bearer", "expires_in": seconds, "scope": scope})
}

// grant finds the NFs of the request. TS 33.501 §13.4.1.1.2 has as "Pre-requisite:
// The NF Service consumer (OAuth2.0 client) is registered with the NRF". An NF
// that is not could have a token too "as long as the NRF is able to authenticate
// and authorize" it (§13.4.1.1.1): we do not do that, also with TLS.
func (s *Service) grant(q *profile.TokenRequest, peer *sbi.Peer) (map[string]any, []string, *profile.TokenError) {
	unknown := func(name string) *profile.TokenError {
		return &profile.TokenError{Code: "invalid_client", Description: "no NF is registered with this " + name, Why: name}
	}
	consumer, ok := s.Get(q.ID)
	if !ok {
		return nil, nil, unknown("nfInstanceId")
	}
	// §5.4.2.2.1: "The NRF may verify that the input attributes (e.g. NF type) in the
	// access token request match with the corresponding ones in the public key
	// certificate of the NF service consumer", otherwise invalid_client. The nfType
	// of the request has to be that of the profile (Grant).
	if why := peer.Refuses(consumer.Profile.ID, consumer.Profile.Type); why != "" {
		return nil, nil, &profile.TokenError{Code: "invalid_client", Description: why, Why: "certificate"}
	}
	var source *profile.Profile
	if q.SourceID != "" {
		i, ok := s.Get(q.SourceID)
		if !ok {
			return nil, nil, unknown("sourceNfInstanceId")
		}
		source = i.Profile
	}
	var all []*profile.Profile
	for _, i := range s.All() {
		all = append(all, i.Profile)
	}
	if s.Own != nil {
		all = append(all, s.Own)
	}
	return q.Grant(all, consumer.Profile, source)
}

// refuse answers with an AccessTokenErr (§6.3.5.2.5, RFC 6749 §5.2) and logs it,
// the same one as a warning only the first time.
func (s *Service) refuse(w http.ResponseWriter, q *profile.TokenRequest, e *profile.TokenError) {
	s.Refused.Add(1)
	args := []any{"error", e.Code, "description", e.Description, "why", e.Why}
	key := e.Error()
	if q != nil {
		scope := logs.Clip(strings.Join(q.Scopes, " "))
		args = append(args, "nf", q.ID, "target", logs.Clip(q.Target+q.TargetID), "scope", scope)
		key += " " + q.ID + " " + logs.Clip(q.Target+q.TargetID) + " " + scope
	}
	level := slog.LevelDebug
	s.mu.Lock()
	if !s.warned[key] && len(s.warned) < 200 {
		s.warned[key], level = true, slog.LevelWarn
	}
	s.mu.Unlock()
	s.Log.Log(context.Background(), level, "access token refused", args...)
	answer(w, http.StatusBadRequest, map[string]any{"error": e.Code, "error_description": printable(e.Description)})
}

func answer(w http.ResponseWriter, status int, v map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// printable leaves the characters RFC 6749 §5.2 allows: "%x20-21 / %x23-5B / %x5D-7E".
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '?'
		}
		return r
	}, s)
}
