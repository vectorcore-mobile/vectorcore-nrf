// Package disc is the NF discovery service, Nnrf_NFDiscovery (TS 29.510 §5.3
// and §6.2). What matches is decided in profile.Search.
package disc

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

// Features are those we have (§6.2.9): Service-Map (6), and
// Query-SBIProtoc17-Ext1 (26), the exclude-... parameters. Of others we support
// a part of the parameters, which is not enough to name them (NOTE 1).
const Features = "2000020"

// Config sets up the service. Every field is required.
type Config struct {
	All      func() []store.Instance
	PLMNs    []profile.PLMN
	Validity int // seconds; Open5GS stops if it is 0
	Log      *slog.Logger
}

// Service is safe for concurrent use.
type Service struct {
	Config
	left left

	Counters Counters

	mu     sync.Mutex
	warned map[string]bool // parameters we logged as not supported
}

// Counters are totals since start.
type Counters struct {
	Found, Empty, Refused atomic.Uint64 // answers with NFs, without, and errors
}

// New makes the service.
func New(c Config) *Service {
	return &Service{Config: c, left: left{amfs: map[profile.GUAMI]profile.Role{}}, warned: map[string]bool{}}
}

// API returns the resources of §6.2.3.1.
func (s *Service) API() sbi.API {
	return sbi.API{Name: "nnrf-disc", Version: "v1", Routes: []sbi.Route{{Method: http.MethodGet, Path: "/nf-instances", Handler: s.get}}}
}

// maxLeft bounds the GUAMIs of AMFs that left. It is our limit.
const maxLeft = 10_000

// left remembers how the AMF of a GUAMI was lost, to choose its backup (§6.1.6.2.11).
type left struct {
	mu    sync.Mutex
	amfs  map[profile.GUAMI]profile.Role
	order []profile.GUAMI // may have some that are not in amfs any more
}

// Event takes a change from the store. It does not wait.
func (s *Service) Event(e store.Event) {
	p, role := e.New, profile.Serving
	switch e.Kind {
	case store.Deregistered: // "a de-registration request from an AMF performing a planned removal"
		p, role = e.Old, profile.BackupRemoval
	case store.Expired: // "The NRF can detect if an AMF has failed, using the Heartbeat procedure"
		p, role = e.Old, profile.BackupFailure
	}
	if len(p.AMF) == 0 {
		return
	}
	l := &s.left
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, i := range p.AMF {
		for _, g := range i.GUAMIs {
			if _, there := l.amfs[g]; role == profile.Serving {
				delete(l.amfs, g)
				continue
			} else if !there {
				l.order = append(l.order, g)
			}
			l.amfs[g] = role
		}
	}
	for len(l.order) > maxLeft {
		delete(l.amfs, l.order[0])
		l.order = l.order[1:]
	}
}

// role decides which AMFs answer a query with a GUAMI: those that have it, or if
// "no AMF supporting the requested GUAMI is available" its backups (NOTE 1).
func (s *Service) role(g profile.GUAMI, all []store.Instance) profile.Role {
	failed := false
	for _, i := range all {
		if i.Profile.Has(g, profile.Serving) {
			switch i.Profile.Status {
			case profile.StatusRegistered:
				return profile.Serving
			case profile.StatusSuspended:
				failed = true
			}
		}
	}
	if failed {
		return profile.BackupFailure
	}
	s.left.mu.Lock()
	defer s.left.mu.Unlock()
	return s.left.amfs[g]
}

// found is a match and how it is ranked.
type found struct {
	*profile.Match
	id, tai, locality bool
}

// Find returns the matches, the best first, and what preferredSearch says.
func (s *Service) Find(q *profile.Search) (list []*profile.Match, preferred map[string]any) {
	list, preferred, _ = s.find(q, func(*profile.Profile, string) {})
	return list, preferred
}

// find is Find that also tells reject of every other NF, and why.
func (s *Service) find(q *profile.Search, reject func(p *profile.Profile, why string)) (list []*profile.Match, preferred map[string]any, role profile.Role) {
	all := s.All()
	if q.GUAMI != nil {
		role = s.role(*q.GUAMI, all)
	}
	var fs []found
	ids, tais, localities := 0, 0, 0
	for _, i := range all {
		m, why := q.Match(i.Profile, role)
		if m == nil {
			reject(i.Profile, why)
			continue
		}
		f := found{Match: m}
		f.id, f.tai, f.locality = q.Prefers(m)
		fs = append(fs, f)
	}
	keep := func(n *int, why string, is func(found) bool) {
		if slices.ContainsFunc(fs, is) {
			fs = slices.DeleteFunc(fs, func(f found) bool {
				if !is(f) {
					reject(f.Profile, why)
				}
				return !is(f)
			})
			*n = len(fs)
		}
	}
	// NOTE 8: if preferred instances match "the NRF shall return the corresponding
	// NF profiles; otherwise [...] a list of candidate NF profiles".
	keep(&ids, "preferred-nf-instances", func(f found) bool { return f.id })
	// "or the NRF shall return NF profiles not matching the TAI if no NF profile is
	// found matching the TAI".
	keep(&tais, "preferred-tai", func(f found) bool { return f.tai })
	// The order has no meaning in the text, but it decides who is left out by a
	// limit: first the preferred locality, then the lowest priority value and load.
	// By the ID in the end, so that the same answer has the same entity tag.
	slices.SortStableFunc(fs, func(a, b found) int {
		return cmp.Or(-compareBool(a.locality, b.locality), compareRating(a.Profile, b.Profile))
	})
	for _, f := range fs {
		list = append(list, f.Match)
		if f.locality {
			localities++
		}
	}
	if q.PreferredTAI != nil || q.PreferredLocality != "" {
		preferred = map[string]any{} // §6.2.6.2.6
	}
	if q.PreferredTAI != nil {
		preferred["preferredTaiMatchInd"] = tais > 0
	}
	if q.PreferredLocality != "" {
		preferred["preferredLocalityMatchInd"] = localities > 0
		preferred["otherLocalityInd"] = localities < len(fs)
	}
	return list, preferred, role
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func compareRating(a, b *profile.Profile) int {
	value := func(n *int) int {
		if n == nil {
			return 1 << 16 // after all that are given
		}
		return *n
	}
	return cmp.Or(cmp.Compare(value(a.Rating.Priority), value(b.Rating.Priority)),
		cmp.Compare(value(a.Rating.Load), value(b.Rating.Load)), cmp.Compare(a.ID, b.ID))
}

// get is a discovery (§5.3.2.2.2, §6.2.3.2.3.1). Nothing found is 200 with no
// instances. That also hides NFs the requester may not know of; 403 is for a
// policy on who may discover a type of NF, and we have none.
func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	q, err := profile.ParseSearch(r.URL.RawQuery, s.PLMNs)
	if err != nil {
		s.Counters.Refused.Add(1)
		s.fail(w, err)
		return
	}
	if err := sbi.PeerOf(r).Check(q.Requester.ID, q.Requester.NFType); err != nil {
		s.Counters.Refused.Add(1)
		s.Log.Warn("discovery refused", "err", err, "requester", q.Requester.NFType, "certificate", logs.Clip(sbi.PeerOf(r).Name))
		s.fail(w, err)
		return
	}
	s.warn(q)
	list, preferred := s.Find(q)
	body, n, err := s.answer(q, list, preferred)
	if err != nil {
		s.Log.Error("discovery failed", "err", err)
		sbi.WriteProblem(w, sbi.Problem{Status: http.StatusInternalServerError, Cause: "SYSTEM_FAILURE"})
		return
	}
	if len(list) > 0 {
		s.Counters.Found.Add(1)
	} else {
		s.Counters.Empty.Add(1)
	}
	s.Log.Debug("discovery", "requester", q.Requester.NFType, "target", q.Target, "found", len(list), "returned", n)
	hash := sha256.Sum256(body)
	etag := fmt.Sprintf(`"%x"`, hash[:16])
	h := w.Header()
	h.Set("ETag", etag) // §6.2.2.2.4
	h.Set("Cache-Control", fmt.Sprintf("max-age=%d", s.Validity))
	if sbi.NoneMatch(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	var p *sbi.Problem
	if !errors.As(err, &p) {
		p = &sbi.Problem{Status: http.StatusInternalServerError, Cause: "SYSTEM_FAILURE"}
	}
	sbi.WriteProblem(w, *p)
}

// answer makes the SearchResult (§6.2.6.2.2) with as many instances as limit and
// max-payload-size allow.
func (s *Service) answer(q *profile.Search, list []*profile.Match, preferred map[string]any) (body []byte, n int, err error) {
	rest := map[string]any{"validityPeriod": s.Validity, "nrfSupportedFeatures": Features}
	if preferred != nil {
		rest["preferredSearch"] = preferred
	}
	const start = `{"nfInstances":[`
	reserve := len(start) + 200 // for the rest, which is short
	body = append(body, start...)
	for _, m := range list {
		if q.Limit > 0 && n == q.Limit {
			break
		}
		b, err := jsondoc.Encode(q.View(m))
		if err != nil {
			return nil, 0, err
		}
		if len(body)+len(b)+reserve > q.MaxPayload {
			break
		}
		if n > 0 {
			body = append(body, ',')
		}
		body = append(body, b...)
		n++
	}
	if n < len(list) {
		rest["numNfInstComplete"] = len(list)
	}
	b, err := jsondoc.Encode(rest)
	if err != nil {
		return nil, 0, err
	}
	return append(append(body, "],"...), b[1:]...), n, nil
}

// warn logs a parameter we ignore, the first time only.
func (s *Service) warn(q *profile.Search) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range q.Ignored {
		key := q.Target + " " + name
		if len(key) > 100 || len(s.warned) >= 200 || s.warned[key] {
			continue
		}
		s.warned[key] = true
		s.Log.Warn("a discovery parameter is not supported and ignored, as TS 29.510 asks: the answer can have NFs that do not fit",
			"parameter", name, "target", strings.ToValidUTF8(q.Target, "?"), "requester", q.Requester.NFType)
	}
}
