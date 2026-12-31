package nfm

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
	"vectorcore-nrf/internal/subs"
)

const (
	id      = "4947a69a-f61b-4bc1-b9da-47c9c5d14b64"
	apiRoot = "http://nrf.example:7777"
	uri     = base + "/" + id
)

var limits = profile.Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

type nrf struct {
	http.Handler
	store *store.Store
}

func start(t testing.TB) nrf {
	var s *store.Store
	log := slog.New(slog.DiscardHandler)
	m, err := subs.New(subs.Config{APIRoot: apiRoot, Validity: time.Hour, MaxSubscriptions: 100, MaxBytes: 4096, MaxDepth: 16, LoadChange: 10,
		Grace: time.Minute, Timeout: time.Second, RetryMax: time.Second, PingInterval: time.Minute, StateFile: filepath.Join(t.TempDir(), "nrf.json"),
		Find: func(id string) (*profile.Profile, bool) { i, ok := s.Get(id); return i.Profile, ok }, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	s = store.New(store.Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 10 * time.Second, RemoveAfter: time.Minute,
		PLMNs: []profile.PLMN{{MCC: "001", MNC: "01"}}, Profile: limits, MaxInstances: 100, MaxBytes: 1 << 20, OnEvent: m.Event})
	t.Cleanup(s.Close)
	return nrf{sbi.NewRouter(API(Config{Store: s, Subs: m, Bodies: &sbi.Bodies{Max: 64 << 10, MaxTotal: 1 << 20}, Profile: limits,
		APIRoot: apiRoot, Log: log})), s}
}

// do sends a request. headers are pairs of name and value; a Content-Type is
// set for a body.
func (n nrf) do(method, uri, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, uri, strings.NewReader(body))
	switch method {
	case "PUT", "POST":
		r.Header.Set("Content-Type", "application/json")
	case "PATCH":
		r.Header.Set("Content-Type", "application/json-patch+json")
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	return w
}

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func nf(id, nfType, more string) string {
	return `{"nfInstanceId":"` + id + `","nfType":"` + nfType + `","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]` + more + `}`
}

func object(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	return m
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, cause string) {
	t.Helper()
	if w.Code != status {
		t.Errorf("status %d %s, want %d", w.Code, w.Body, status)
		return
	}
	if status < 400 {
		return
	}
	if got, _ := object(t, w)["cause"].(string); got != cause || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("%s: %s, want cause %q", w.Header().Get("Content-Type"), w.Body, cause)
	}
}

const heartbeat = `[{"op":"replace","path":"/nfStatus","value":"REGISTERED"}]`

// §5.2.2.2.2, §5.2.2.3.1, §5.2.2.4.1, §5.2.2.9.1 and §6.1.2.2.4.
func TestLifeOfAnInstance(t *testing.T) {
	n := start(t)
	expect(t, n.do("GET", uri, ""), 404, "")
	expect(t, n.do("PATCH", uri, heartbeat), 404, "")
	expect(t, n.do("DELETE", uri, ""), 404, "")

	w := n.do("PUT", uri, nf(id, "SMF", `,"vendorSpecific-010415":{"a":1}`))
	expect(t, w, 201, "")
	if got := w.Header().Get("Location"); got != apiRoot+"/nnrf-nfm/v1/nf-instances/"+id {
		t.Error("Location:", got)
	}
	tag := w.Header().Get("ETag")
	if p := object(t, w); p["heartBeatTimer"] != 10.0 || p["plmnList"] == nil || p["vendorSpecific-010415"] == nil || tag == "" ||
		w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("%v %v", w.Header(), p)
	}

	w = n.do("GET", uri, "")
	expect(t, w, 200, "")
	if w.Header().Get("ETag") != tag || object(t, w)["vendorSpecific-010415"] == nil {
		t.Errorf("%v %s", w.Header(), w.Body)
	}
	for _, match := range []string{tag, "W/" + tag, `"x", ` + tag, "*"} {
		if w := n.do("GET", uri, "", "If-None-Match", match); w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != tag {
			t.Errorf("If-None-Match %s: %d", match, w.Code)
		}
	}
	expect(t, n.do("GET", uri, "", "If-None-Match", `"x"`), 200, "")

	w = n.do("PUT", uri, nf(id, "SMF", `,"priority":1`))
	expect(t, w, 200, "")
	if w.Header().Get("Location") != "" || w.Header().Get("ETag") == tag || object(t, w)["priority"] != 1.0 {
		t.Errorf("%v %s", w.Header(), w.Body)
	}
	expect(t, n.do("PATCH", uri, `[{"op":"remove","path":"/priority"}]`, "If-Match", tag), 412, "")
	expect(t, n.do("PUT", uri, nf(id, "SMF", ""), "If-Match", tag), 412, "")
	expect(t, n.do("DELETE", uri, "", "If-Match", tag), 412, "")
	// Several header lines are one list (RFC 9110 §5.3).
	w = n.do("PATCH", uri, `[{"op":"replace","path":"/priority","value":2}]`, "If-Match", tag, "If-Match", w.Header().Get("ETag"))
	expect(t, w, 200, "")
	if object(t, w)["priority"] != 2.0 || w.Header().Get("ETag") == "" {
		t.Errorf("%v %s", w.Header(), w.Body)
	}
	w = n.do("DELETE", uri, "")
	expect(t, w, 204, "")
	if w.Body.Len() != 0 {
		t.Error("a body in 204")
	}
	expect(t, n.do("GET", uri, ""), 404, "")
}

func TestErrors(t *testing.T) {
	n := start(t)
	other := base + "/" + number(1)
	expect(t, n.do("PUT", other, nf(id, "SMF", "")), 400, "MANDATORY_IE_INCORRECT")
	expect(t, n.do("PUT", uri, `{}`), 400, "MANDATORY_IE_MISSING")
	expect(t, n.do("PUT", uri, `{`), 400, "INVALID_MSG_FORMAT")
	expect(t, n.do("PUT", uri, nf(id, "SMF", `,"load":101`)), 400, "OPTIONAL_IE_INCORRECT")
	expect(t, n.do("PUT", uri+"?a=1", nf(id, "SMF", "")), 400, "INVALID_QUERY_PARAM") // 29.500 §5.2.9
	expect(t, n.do("PUT", uri, strings.Repeat(" ", 64<<10)+"{}"), 413, "")
	expect(t, n.do("POST", uri, ""), 405, "")
	expect(t, n.do("HEAD", uri, ""), 501, "")
	expect(t, n.do("PUT", base, ""), 405, "")
	if len(n.store.All()) != 0 {
		t.Error("something was stored")
	}
	// The case of a UUID does not matter.
	expect(t, n.do("PUT", base+"/"+strings.ToUpper(id), nf(id, "SMF", "")), 201, "")
	expect(t, n.do("PATCH", uri+"?a=1", heartbeat), 400, "INVALID_QUERY_PARAM")
	expect(t, n.do("DELETE", uri+"?a=1", ""), 400, "INVALID_QUERY_PARAM")
	expect(t, n.do("GET", uri+"?a=1", ""), 200, "")
	expect(t, n.do("PATCH", uri, `[{"op":"replace","path":"/x","value":1}]`), 409, "")
	expect(t, n.do("PATCH", uri, `[{"op":"replace","path":"/nfInstanceId","value":"`+number(1)+`"}]`), 403, "MODIFICATION_NOT_ALLOWED")
	expect(t, n.do("PATCH", uri, `{}`), 400, "INVALID_MSG_FORMAT")
	r := httptest.NewRequest("PATCH", uri, strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/merge-patch+json")
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	expect(t, w, 415, "")
	if w.Header().Get("Accept-Patch") != "application/json-patch+json" {
		t.Errorf("%v", w.Header())
	}
}

// §5.2.2.3.2 and §6.1.2.2.4: 204 and no ETag for a heartbeat, 200 for others.
func TestHeartbeat(t *testing.T) {
	n := start(t)
	const svc = `,"load":1,"nfServiceList":{"a":{"serviceInstanceId":"a","serviceName":"nsmf-pdusession","scheme":"http","nfServiceStatus":"REGISTERED",
		"load":1,"versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}}`
	expect(t, n.do("PUT", uri, nf(id, "SMF", svc)), 201, "")
	const status = `{"op":"replace","path":"/nfStatus","value":"REGISTERED"}`
	for ops, want := range map[string]int{
		status: 204,
		`{"op":"replace","path":"/nfStatus","value":"UNDISCOVERABLE"}`:                              204,
		status + `,{"op":"replace","path":"/load","value":50}`:                                      204, // the example in the text
		status + `,{"op":"replace","path":"/nfServiceList/a/load","value":5}`:                       204,
		status + `,{"op":"add","path":"/loadTimeStamp","value":"2026-01-02T03:04:05Z"}`:             204,
		status + `,{"op":"replace","path":"/ipv4Addresses/0","value":"192.0.2.9"}`:                  200,
		status + `,{"op":"remove","path":"/load"},{"op":"add","path":"/load","value":1}`:            200,
		`{"op":"replace","path":"/load","value":3}`:                                                 200,
		`{"op":"replace","path":"/nfStatus","value":"SUSPENDED"}`:                                   200,
		`{"op":"add","path":"/nfStatus","value":"REGISTERED"}`:                                      200,
		status + `,{"op":"replace","path":"/nfServiceList/a/nfServiceStatus","value":"REGISTERED"}`: 200,
	} {
		w := n.do("PATCH", uri, "["+ops+"]")
		if w.Code != want || (w.Header().Get("ETag") != "") != (want == 200) || (w.Body.Len() > 0) != (want == 200) {
			t.Errorf("%s: %d %v %s", ops, w.Code, w.Header(), w.Body)
		}
	}
}

// §6.1.3.3.3.1 and §6.1.6.2.2 NOTE 15.
func TestRequesterFeatures(t *testing.T) {
	n := start(t)
	svc := `{"serviceInstanceId":"a","serviceName":"nsmf-pdusession","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}`
	expect(t, n.do("PUT", uri, nf(id, "SMF", `,"nfServiceList":{"a":`+svc+`}`)), 201, "")
	for q, list := range map[string]bool{"": false, "?requester-features=1": true, "?requester-features=0005": true, "?requester-features=F": true,
		"?requester-features=4": false, "?requester-features=10": false, "?requester-features=": false,
		"?requester-features=" + strings.Repeat("f", 100): true} {
		w := n.do("GET", uri+q, "")
		expect(t, w, 200, "")
		p := object(t, w)
		_, isMap := p["nfServiceList"].(map[string]any)
		_, isArray := p["nfServices"].([]any)
		if isMap != list || isArray == list {
			t.Errorf("%s: %s", q, w.Body)
		}
	}
	for _, q := range []string{"?requester-features=x", "?requester-features=1&requester-features=1"} {
		expect(t, n.do("GET", uri+q, ""), 400, "OPTIONAL_QUERY_PARAM_INCORRECT")
	}
}

// §5.2.2.8.1, §6.1.3.2.3.1, §6.1.6.2.25; TS 29.501 §4.9.4.
func TestList(t *testing.T) {
	n := start(t)
	w := n.do("GET", base, "")
	expect(t, w, 200, "")
	if w.Body.String() != `{"_links":{"self":{"href":"`+apiRoot+base+`"}},"totalItemCount":0}` {
		t.Errorf("empty: %s", w.Body)
	}
	for i := range 5 {
		expect(t, n.do("PUT", base+"/"+number(i), nf(number(i), []string{"SMF", "AMF"}[i%2], "")), 201, "")
	}
	for q, want := range map[string]struct {
		items []int
		total float64
	}{
		"":                           {[]int{0, 1, 2, 3, 4}, 5},
		"?nf-type=SMF":               {[]int{0, 2, 4}, 3},
		"?nf-type=SMF&limit=2":       {[]int{0, 2}, 3},
		"?nf-type=CUSTOM_X":          {nil, 0},
		"?limit=9":                   {[]int{0, 1, 2, 3, 4}, 5},
		"?page-number=1&page-size=2": {[]int{0, 1}, 5},
		"?page-number=3&page-size=2": {[]int{4}, 5},
		"?page-number=4&page-size=2": {nil, 5},
		"?page-number=2147483647&page-size=2147483647": {nil, 5},
		"?nf-type=AMF&page-number=2&page-size=1":       {[]int{3}, 2},
		"?unknown=1":                                   {[]int{0, 1, 2, 3, 4}, 5}, // 29.500 §5.2.9
	} {
		w := n.do("GET", base+q, "")
		expect(t, w, 200, "")
		m := object(t, w)
		links := m["_links"].(map[string]any)
		var hrefs []any
		for _, i := range want.items {
			hrefs = append(hrefs, map[string]any{"href": apiRoot + base + "/" + number(i)})
		}
		got, _ := links["item"].([]any)
		if _, there := links["item"]; !reflect.DeepEqual(got, hrefs) || there != (want.items != nil) || m["totalItemCount"] != want.total ||
			links["self"].(map[string]any)["href"] != apiRoot+base+q || w.Header().Get("Content-Type") != "application/3gppHal+json" {
			t.Errorf("%s: %s", q, w.Body)
		}
	}
	for _, q := range []string{"limit=0", "limit=x", "limit=-1", "limit=99999999999", "page-number=1", "page-size=1", "page-number=0&page-size=1",
		"limit=1&page-number=1&page-size=1", "nf-type=A&nf-type=B"} {
		expect(t, n.do("GET", base+"?"+q, ""), 400, "OPTIONAL_QUERY_PARAM_INCORRECT")
	}
	expect(t, n.do("GET", base+"?nf-type=%zz", ""), 400, "INVALID_MSG_FORMAT")

	// NOTE 2: the tag changes when the items do, and is the same for all pages.
	tag := func(q string) string { return n.do("GET", base+q, "").Header().Get("ETag") }
	before := tag("?page-number=1&page-size=2")
	expect(t, n.do("PATCH", base+"/"+number(0), `[{"op":"add","path":"/priority","value":1}]`), 200, "")
	if tag("?page-number=2&page-size=2") != before {
		t.Error("the tag changed without a reason")
	}
	expect(t, n.do("GET", base, "", "If-None-Match", before), 304, "")
	expect(t, n.do("DELETE", base+"/"+number(0), ""), 204, "")
	if tag("?page-number=2&page-size=2") == before {
		t.Error("the tag is the same after a removal")
	}
}

// §6.1.3.2.3.2, §6.1.6.2.68, TS 29.500 §6.9.2.1.
func TestOptions(t *testing.T) {
	w := start(t).do("OPTIONS", base, "")
	expect(t, w, 200, "")
	if w.Body.String() != `{"supportedFeatures":"5"}` || w.Header().Get("Accept-Encoding") != "gzip" {
		t.Errorf("%v %s", w.Header(), w.Body)
	}
}

func TestCompressedRegistration(t *testing.T) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = io.WriteString(z, nf(id, "SMF", ""))
	_ = z.Close()
	expect(t, start(t).do("PUT", uri, b.String(), "Content-Encoding", "gzip"), 201, "")
}

// An NF that is gone can still be read, with its status, until it is removed.
//
// DEV-003: but it is not in the list, although §5.2.2.8.1 wants every registered
// NF there. An Open5GS NF that starts takes over all it finds in the list and
// does not look at nfStatus when it chooses one (ogs_sbi_discovery_param_is_matched,
// lib/sbi/context.c, 157f611). Do not "fix" this without temp/DEVIATIONS.md.
func TestSuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t)
		expect(t, n.do("PUT", uri, nf(id, "SMF", "")), 201, "")
		listed := func(want bool) string {
			t.Helper()
			var tag string
			for _, q := range []string{"?nf-type=SMF", ""} {
				w := n.do("GET", base+q, "")
				expect(t, w, 200, "")
				if (object(t, w)["totalItemCount"] == 1.0) != want || strings.Contains(w.Body.String(), uri+`"`) != want {
					t.Errorf("%q, want it listed: %v: %s", q, want, w.Body)
				}
				tag = w.Header().Get("ETag")
			}
			return tag
		}
		before := listed(true)
		time.Sleep(21 * time.Second)
		synctest.Wait()
		w := n.do("GET", uri, "")
		expect(t, w, 200, "")
		if object(t, w)["nfStatus"] != "SUSPENDED" {
			t.Errorf("%s", w.Body)
		}
		if listed(false) == before {
			t.Error("the list changed, its tag did not")
		}
		expect(t, n.do("PATCH", uri, heartbeat), 204, "")
		listed(true)
		if w := n.do("GET", uri, ""); object(t, w)["nfStatus"] != "REGISTERED" {
			t.Errorf("%s", w.Body)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		expect(t, n.do("PATCH", uri, heartbeat), 404, "")
	})
}

// §5.2.2.5, §5.2.2.7, §6.1.3.4 and §6.1.3.5.
func TestSubscriptions(t *testing.T) {
	n := start(t)
	const all = apiRoot + subscriptions
	const body = `{"nfStatusNotificationUri":"http://192.0.2.9/notify","reqNfType":"AMF","subscrCond":{"nfType":"SMF"}}`
	expect(t, n.do("POST", subscriptions, `{}`), 400, "MANDATORY_IE_MISSING")
	expect(t, n.do("POST", subscriptions+"?a=1", body), 400, "INVALID_QUERY_PARAM")
	// TS 29.571 §5.2.4.6: how a query parameter is named.
	if p := object(t, n.do("POST", subscriptions+"?a=1", body))["invalidParams"].([]any)[0].(map[string]any)["param"]; p != "query: a" {
		t.Error(p)
	}
	if p := object(t, n.do("GET", base+"?limit=x", ""))["invalidParams"].([]any)[0].(map[string]any)["param"]; p != "query: limit" {
		t.Error(p)
	}
	expect(t, n.do("GET", subscriptions, ""), 405, "")
	w := n.do("POST", subscriptions, body)
	expect(t, w, 201, "")
	sub := object(t, w)["subscriptionId"].(string)
	if w.Header().Get("Location") != all+"/"+sub || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("%v", w.Header())
	}
	one := subscriptions + "/" + sub
	patch := func(d time.Duration) string {
		return `[{"op":"replace","path":"/validityTime","value":"` + time.Now().Add(d).UTC().Format(time.RFC3339) + `"}]`
	}
	if w := n.do("PATCH", one, patch(time.Minute)); w.Code != 204 || w.Body.Len() != 0 {
		t.Error(w.Code, w.Body)
	}
	w = n.do("PATCH", one, patch(2*time.Hour))
	expect(t, w, 200, "")
	if object(t, w)["validityTime"] == nil { // Open5GS needs it
		t.Errorf("%s", w.Body)
	}
	expect(t, n.do("DELETE", one, ""), 204, "")
	expect(t, n.do("DELETE", one, ""), 404, "SUBSCRIPTION_NOT_FOUND")
	expect(t, n.do("PATCH", one, patch(time.Minute)), 404, "SUBSCRIPTION_NOT_FOUND")
}

// Whatever comes, the answer is a valid one and never our own failure.
func FuzzService(f *testing.F) {
	f.Add("PUT", "", "", []byte(nf(id, "SMF", "")))
	f.Add("PATCH", "", "", []byte(heartbeat))
	f.Add("GET", "requester-features=1", `"x", *`, []byte(nil))
	f.Add("GET", "page-number=1&page-size=2&nf-type=SMF&limit=3", "", []byte(nil))
	f.Add("DELETE", "a", "*", []byte(nil))
	f.Add("OPTIONS", "", "", []byte(nil))
	n := start(f)
	f.Fuzz(func(t *testing.T, method, query, match string, body []byte) {
		for _, path := range []string{base, uri, subscriptions, subscriptions + "/x"} {
			n.do("PUT", uri, nf(id, "SMF", `,"nfServices":[{"serviceInstanceId":"a","serviceName":"x","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}]`))
			r := httptest.NewRequest("GET", path, bytes.NewReader(body))
			r.Method, r.URL.RawQuery = method, query
			r.Header.Set("If-Match", match)
			r.Header.Set("If-None-Match", match)
			r.Header.Set("Content-Type", map[string]string{"PUT": "application/json", "POST": "application/json", "PATCH": "application/json-patch+json"}[method])
			w := httptest.NewRecorder()
			n.ServeHTTP(w, r)
			if w.Code >= 500 && w.Code != 501 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if hasBody := w.Code != 204 && w.Code != 304; hasBody != json.Valid(w.Body.Bytes()) {
				t.Fatalf("%d with the body %q", w.Code, w.Body)
			}
		}
	})
}

// Every request gives back what it took of the limit for all bodies, which is
// 1 MiB here: these are 5 MiB, one after the other.
func TestBodiesAreReleased(t *testing.T) {
	n := start(t)
	pad := strings.Repeat(" ", 60_000)
	expect(t, n.do("PUT", uri, nf(id, "SMF", "")), 201, "")
	for range 20 {
		expect(t, n.do("PUT", uri, pad+nf(id, "SMF", "")), 200, "")
		expect(t, n.do("PUT", uri, pad+"{"), 400, "INVALID_MSG_FORMAT")
		expect(t, n.do("PATCH", uri, pad+heartbeat), 204, "")
		expect(t, n.do("PATCH", uri, pad+"{"), 400, "INVALID_MSG_FORMAT")
	}
}

// By its certificate, an NF can do things only as itself: TS 33.501 §13.1.0, "The
// identities in the end entity certificates shall be used for authentication and
// policy checks".
func TestCertificate(t *testing.T) {
	n := start(t)
	as := func(id, nfType string) nrf {
		return nrf{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.ServeHTTP(w, sbi.WithPeer(r, &sbi.Peer{IDs: []string{id}, Types: []string{nfType}}))
		}), n.store}
	}
	smf, other := as(number(1), "SMF"), as(number(2), "SMF")
	uri, body := base+"/"+number(1), `{"nfInstanceId":"`+number(1)+`","nfType":"SMF","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]}`
	const js, patch = "application/json", "application/json-patch+json"
	const heartbeat = `[{"op":"replace","path":"/nfStatus","value":"REGISTERED"}]`
	expect(t, other.do("PUT", uri, body, "Content-Type", js), 403, "")
	expect(t, as(number(1), "AMF").do("PUT", uri, body, "Content-Type", js), 403, "")
	expect(t, smf.do("PUT", uri, body, "Content-Type", js), 201, "")
	expect(t, other.do("PUT", uri, body, "Content-Type", js), 403, "")
	expect(t, other.do("PATCH", uri, heartbeat, "Content-Type", patch), 403, "")
	expect(t, smf.do("PATCH", uri, heartbeat, "Content-Type", patch), 204, "")
	expect(t, smf.do("PATCH", uri, `[{"op":"replace","path":"/nfType","value":"UDM"}]`, "Content-Type", patch), 403, "")
	expect(t, other.do("DELETE", uri, ""), 403, "")
	if i, ok := n.store.Get(number(1)); !ok || i.Profile.Type != "SMF" {
		t.Error(ok, i)
	}
	sub := `{"nfStatusNotificationUri":"http://192.0.2.1/","reqNfType":"SMF","reqNfInstanceId":"` + number(1) + `","subscrCond":{"nfType":"AMF"}}`
	expect(t, other.do("POST", subscriptions, sub, "Content-Type", js), 403, "")
	w := smf.do("POST", subscriptions, sub, "Content-Type", js)
	expect(t, w, 201, "")
	at := strings.TrimPrefix(w.Header().Get("Location"), apiRoot)
	expect(t, other.do("PATCH", at, `[{"op":"replace","path":"/validityTime","value":"2999-01-01T00:00:00Z"}]`, "Content-Type", patch), 403, "")
	expect(t, other.do("DELETE", at, ""), 403, "")
	expect(t, smf.do("DELETE", at, ""), 204, "")
	typeOnly := nrf{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.ServeHTTP(w, sbi.WithPeer(r, &sbi.Peer{Types: []string{"AMF"}}))
	}), n.store}
	expect(t, typeOnly.do("PUT", uri, strings.Replace(body, "SMF", "AMF", 1), "Content-Type", js), 403, "")
	expect(t, typeOnly.do("DELETE", uri, ""), 403, "")
	expect(t, as(number(9), "SCP").do("DELETE", uri, ""), 204, "") // for the SMF
}
