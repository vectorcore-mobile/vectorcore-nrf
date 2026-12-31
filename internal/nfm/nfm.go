// Package nfm is the NF management service, Nnrf_NFManagement (TS 29.510 §5.2
// and §6.1).
package nfm

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
	"vectorcore-nrf/internal/subs"
)

// Config sets up the service. Every field is required.
type Config struct {
	Store   *store.Store
	Subs    *subs.Manager
	Bodies  *sbi.Bodies
	Profile profile.Limits
	APIRoot string // the start of our URIs, without "/" at the end
	Log     *slog.Logger
}

type service struct{ Config }

const base = "/nnrf-nfm/v1/nf-instances"

const subscriptions = "/nnrf-nfm/v1/subscriptions"

// featureServiceMap is the first feature of §6.1.9.
const featureServiceMap = 1 << 0

// API returns the resources of §6.1.3.1.
func API(c Config) sbi.API {
	s := service{c}
	const one = "/nf-instances/{nfInstanceID}"
	return sbi.API{Name: "nnrf-nfm", Version: "v1", Routes: []sbi.Route{
		{Method: http.MethodGet, Path: "/nf-instances", Handler: s.list},
		{Method: http.MethodOptions, Path: "/nf-instances", Handler: s.options},
		{Method: http.MethodGet, Path: one, Handler: s.get},
		{Method: http.MethodPut, Path: one, Handler: s.put},
		{Method: http.MethodPatch, Path: one, Handler: s.patch},
		{Method: http.MethodDelete, Path: one, Handler: s.remove},
		{Method: http.MethodPost, Path: "/subscriptions", Handler: s.subscribe},
		{Method: http.MethodPatch, Path: "/subscriptions/{subscriptionID}", Handler: s.extend},
		{Method: http.MethodDelete, Path: "/subscriptions/{subscriptionID}", Handler: s.unsubscribe},
	}}
}

func (s service) fail(w http.ResponseWriter, err error) {
	var p *sbi.Problem
	if !errors.As(err, &p) {
		s.Log.Error("request failed", "err", err)
		p = &sbi.Problem{Status: http.StatusInternalServerError, Cause: "SYSTEM_FAILURE"}
	}
	sbi.WriteProblem(w, *p)
}

// own checks that the sender may change this NF instance. If its certificate has
// only a type, it cannot at least take the place of an NF of another one.
func (s service) own(r *http.Request, id string) error {
	i, ok := s.Store.Get(id)
	if !ok {
		return sbi.PeerOf(r).Check(id, "")
	}
	return sbi.PeerOf(r).Check(id, i.Profile.Type)
}

// refused answers an NF whose certificate is of another NF. TS 33.501 §13.3.1.3:
// "After successful authentication between NRF and NF, the NRF shall decide
// whether the NF is authorized to perform discovery and registration."
func (s service) refused(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Warn("NF refused", "err", err, "method", r.Method, "path", logs.Clip(r.URL.Path), "certificate", logs.Clip(sbi.PeerOf(r).Name))
	s.fail(w, err)
}

func write(w http.ResponseWriter, status int, mediaType, etag string, body []byte) {
	w.Header().Set("Content-Type", mediaType)
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// noQuery refuses query parameters of a method that changes something: none of
// ours has any (TS 29.500 §5.2.9).
func noQuery(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery == "" {
		return true
	}
	p := sbi.Problem{Status: http.StatusBadRequest, Cause: "INVALID_QUERY_PARAM", Detail: "this method has no query parameters"}
	for k := range r.URL.Query() {
		if len(p.InvalidParams) < 10 {
			p.InvalidParams = append(p.InvalidParams, sbi.InvalidParam{Param: "query: " + k})
		}
	}
	sbi.WriteProblem(w, p)
	return false
}

// put registers an NF instance (§5.2.2.2.2) or replaces its profile
// (§5.2.2.3.1).
//
// The answer has the complete profile, also to an NF that can take only the
// changes: "The NRF may return NF Profile changes" (Annex B).
func (s service) put(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	body, release, ok := s.Bodies.Read(w, r, "application/json")
	if !ok {
		return
	}
	defer release()
	p, err := profile.Parse(body, s.Profile)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !strings.EqualFold(p.ID, r.PathValue("nfInstanceID")) {
		s.fail(w, &sbi.Problem{Status: http.StatusBadRequest, Cause: "MANDATORY_IE_INCORRECT",
			Detail: "the ID in the profile is not the one in the URI", InvalidParams: []sbi.InvalidParam{{Param: "/nfInstanceId"}}})
		return
	}
	err = s.own(r, p.ID)
	if err == nil {
		err = sbi.PeerOf(r).Check(p.ID, p.Type)
	}
	if err != nil {
		s.refused(w, r, err)
		return
	}
	i, created, err := s.Store.Put(p, sbi.ListHeader(r, "If-Match"))
	if err != nil {
		s.fail(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", s.APIRoot+base+"/"+i.Profile.ID)
	}
	write(w, status, "application/json", i.ETag, i.Profile.JSON())
}

// patch changes a profile (§5.2.2.3.1) or takes a heartbeat (§5.2.2.3.2).
func (s service) patch(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	body, release, ok := s.Bodies.Read(w, r, "application/json-patch+json")
	if !ok {
		return
	}
	defer release()
	peer, id := sbi.PeerOf(r), r.PathValue("nfInstanceID")
	if err := s.own(r, id); err != nil {
		s.refused(w, r, err)
		return
	}
	i, _, err := s.Store.Patch(id, sbi.ListHeader(r, "If-Match"), body,
		func(p *profile.Profile) error { return peer.Check(p.ID, p.Type) }) // a patch can change the type
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.isHeartbeat(body) {
		// §5.2.2.3.2: "the NRF should return "204 No Content"". No ETag, also if the
		// load changed it: it "shall not be included in HTTP responses for Heart-Beat
		// operation" (§6.1.2.2.4).
		w.WriteHeader(http.StatusNoContent)
		return
	}
	write(w, http.StatusOK, "application/json", i.ETag, i.Profile.JSON())
}

var loadPath = regexp.MustCompile(`^(/nfServiceList/[^/]+|/nfServices/[0-9]+)?/load(TimeStamp)?$`)

// isHeartbeat: a "replace" of nfStatus with REGISTERED or UNDISCOVERABLE, and
// perhaps the load of the NF and its services (§5.2.2.3.2). The patch has been
// applied, so it is valid.
func (s service) isHeartbeat(body []byte) bool {
	ops, err := jsondoc.ParsePatch(body, jsondoc.Limits{MaxDepth: s.Profile.MaxDepth, MaxOps: s.Profile.MaxPatchOps})
	if err != nil {
		return false
	}
	status := false
	for _, o := range ops {
		switch {
		case o.Path == "/nfStatus" && o.Op == "replace" && (o.Value() == "REGISTERED" || o.Value() == "UNDISCOVERABLE"):
			status = true
		case loadPath.MatchString(o.Path) && (o.Op == "replace" || o.Op == "add"):
		default:
			return false
		}
	}
	return status
}

// remove deregisters an NF instance (§5.2.2.4.1).
func (s service) remove(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	if err := s.own(r, r.PathValue("nfInstanceID")); err != nil {
		s.refused(w, r, err)
		return
	}
	if err := s.Store.Remove(r.PathValue("nfInstanceID"), sbi.ListHeader(r, "If-Match")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// options tells what the NRF can do (§6.1.3.2.3.2, §6.1.6.2.68).
func (s service) options(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	w.Header().Set("Accept-Encoding", "gzip") // in requests: TS 29.500 §6.9.2.1
	write(w, http.StatusOK, "application/json", "", []byte(`{"supportedFeatures":"`+subs.NRFFeatures+`"}`))
}

// query is the parameters of a GET.
type query struct {
	url.Values
	wrong *sbi.Problem
}

func readQuery(r *http.Request) *query {
	v, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return &query{wrong: &sbi.Problem{Status: http.StatusBadRequest, Cause: "INVALID_MSG_FORMAT", Detail: "the query cannot be read"}}
	}
	return &query{Values: v}
}

// refuse notes the first wrong parameter. TS 29.500 table 5.2.7.2-1.
func (q *query) refuse(name, reason string) {
	if q.wrong == nil {
		q.wrong = &sbi.Problem{Status: http.StatusBadRequest, Cause: "OPTIONAL_QUERY_PARAM_INCORRECT",
			InvalidParams: []sbi.InvalidParam{{Param: "query: " + name, Reason: reason}}}
	}
}

// one returns a parameter of cardinality 0..1.
func (q *query) one(name string) (string, bool) {
	v := q.Values[name]
	if len(v) > 1 {
		q.refuse(name, "is there more than once")
	}
	if len(v) == 0 {
		return "", false
	}
	return v[0], true
}

// positive returns a number from 1, or 0 if it is not there.
func (q *query) positive(name string) int {
	s, ok := q.one(name)
	if !ok {
		return 0
	}
	n, err := strconv.ParseUint(s, 10, 31)
	if err != nil || n == 0 {
		q.refuse(name, "must be an integer from 1")
	}
	return int(n)
}

// serviceMap reads the features of the requester (TS 29.571 §5.2.2): the first
// feature is the lowest bit of the last hexadecimal digit.
func (q *query) serviceMap(name string) bool {
	s, ok := q.one(name)
	if !ok || s == "" {
		return false
	}
	if strings.Trim(s, "0123456789abcdefABCDEF") != "" {
		q.refuse(name, "must be hexadecimal")
		return false
	}
	n, _ := strconv.ParseUint(s[len(s)-1:], 16, 8)
	return n&featureServiceMap != 0
}

// unchanged answers 304 if the requester has the current version.
func unchanged(w http.ResponseWriter, r *http.Request, etag string) bool {
	if !sbi.NoneMatch(r, etag) {
		return false
	}
	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusNotModified)
	return true
}

// get returns one profile (§5.2.2.9.1, §6.1.3.3.3.1).
func (s service) get(w http.ResponseWriter, r *http.Request) {
	q := readQuery(r)
	serviceMap := q.serviceMap("requester-features")
	if q.wrong != nil {
		s.fail(w, q.wrong)
		return
	}
	i, ok := s.Store.Get(r.PathValue("nfInstanceID"))
	if !ok {
		s.fail(w, &sbi.Problem{Status: http.StatusNotFound, Detail: "no such NF instance"})
		return
	}
	if unchanged(w, r, i.ETag) {
		return
	}
	// The two forms have the same tag: it is also what If-Match of a PATCH is
	// compared with, and they have different URIs.
	body, err := i.Profile.Render(serviceMap)
	if err != nil {
		s.fail(w, err)
		return
	}
	write(w, http.StatusOK, "application/json", i.ETag, body)
}

type link struct {
	Href string `json:"href"`
}

// uriList is the answer of list (§6.1.6.2.25; TS 29.501 §4.9.4).
type uriList struct {
	Links struct {
		Self link   `json:"self"`
		Item []link `json:"item,omitempty"` // "shall be absent" if there is none
	} `json:"_links"`
	TotalItemCount int `json:"totalItemCount"`
}

// list returns the URIs of all instances, or of one type (§5.2.2.8.1,
// §6.1.3.2.3.1), except those that are SUSPENDED.
func (s service) list(w http.ResponseWriter, r *http.Request) {
	q := readQuery(r)
	nfType, byType := q.one("nf-type")
	limit, number, size := q.positive("limit"), q.positive("page-number"), q.positive("page-size")
	switch {
	case (number == 0) != (size == 0): // NOTE 1
		q.refuse("page-number", "page-number and page-size must be there together")
	case limit != 0 && size != 0:
		q.refuse("limit", "must not be there with page-size")
	}
	if q.wrong != nil {
		s.fail(w, q.wrong)
		return
	}
	var ids []string
	hash := sha256.New()
	for _, i := range s.Store.All() {
		// DEVIATION(DEV-003): a SUSPENDED NF is registered (§5.2.2.8.1) but left out: Open5GS NFs would use it.
		if i.Profile.Status == profile.StatusSuspended {
			continue
		}
		if !byType || i.Profile.Type == nfType {
			ids = append(ids, i.Profile.ID)
			hash.Write([]byte(i.Profile.ID))
		}
	}
	// The tag is of the whole collection, for all pages: NOTE 2 promises the same
	// items "as long as the ETag of the collection resource is not changed".
	etag := fmt.Sprintf(`"%x"`, hash.Sum(nil)[:16])
	if unchanged(w, r, etag) {
		return
	}
	a := uriList{TotalItemCount: len(ids)}
	a.Links.Self.Href = s.APIRoot + r.URL.RequestURI()
	if size != 0 {
		// In 64 bits: the product of two 31-bit numbers fits.
		from := min(int64(number-1)*int64(size), int64(len(ids)))
		ids, limit = ids[from:], size
	}
	if limit != 0 {
		ids = ids[:min(limit, len(ids))]
	}
	for _, id := range ids {
		a.Links.Item = append(a.Links.Item, link{s.APIRoot + base + "/" + id})
	}
	body, err := json.Marshal(a)
	if err != nil {
		s.fail(w, err)
		return
	}
	write(w, http.StatusOK, "application/3gppHal+json", etag, body)
}
