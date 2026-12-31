package disc

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

var plmns = []profile.PLMN{{MCC: "001", MNC: "01"}}

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type nrf struct {
	*Service
	http.Handler
	store *store.Store
	log   *strings.Builder
}

var limits = profile.Limits{MaxBytes: 256 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

func start(t testing.TB) *nrf {
	n := &nrf{log: &strings.Builder{}}
	n.Service = New(Config{All: func() []store.Instance { return n.store.All() }, PLMNs: plmns, Validity: 30,
		Log: slog.New(slog.NewTextHandler(n.log, nil))})
	n.store = store.New(store.Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 5 * time.Second, RemoveAfter: time.Minute, PLMNs: plmns,
		Profile: limits, MaxInstances: 1000, MaxBytes: 8 << 20, OnEvent: n.Event})
	t.Cleanup(n.store.Close)
	n.Handler = sbi.NewRouter(n.API())
	return n
}

func (n *nrf) put(t testing.TB, i int, typ, more string) {
	t.Helper()
	p, err := profile.Parse([]byte(`{"nfInstanceId":"`+number(i)+`","nfType":"`+typ+`","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]`+more+`}`), limits)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.store.Put(p, ""); err != nil {
		t.Fatal(err)
	}
}

const uri = "/nnrf-disc/v1/nf-instances?requester-nf-type=AMF&target-nf-type="

func (n *nrf) get(path string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for i := 0; i < len(header); i += 2 {
		r.Header.Add(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	return w
}

type result struct {
	ValidityPeriod       int
	NFInstances          []struct{ NFInstanceID string }
	NumNFInstComplete    *int
	NRFSupportedFeatures string
	PreferredSearch      map[string]bool
}

// find returns the last digits of the IDs, in order.
func (n *nrf) find(t testing.TB, query string) (ids string, r result) {
	t.Helper()
	w := n.get(uri + query)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.NFInstances == nil {
		t.Fatalf("%v %s", err, w.Body)
	}
	for _, i := range r.NFInstances {
		ids += i.NFInstanceID[35:]
	}
	return ids, r
}

func (n *nrf) expect(t testing.TB, query, want string) result {
	t.Helper()
	ids, r := n.find(t, query)
	if ids != want {
		t.Errorf("%s: %q, want %q", query, ids, want)
	}
	return r
}

// §5.3.2.2.2, §6.2.2.2, §6.2.6.2.2.
func TestAnswer(t *testing.T) {
	n := start(t)
	w := n.get(uri + "SMF")
	if w.Code != 200 || w.Body.String() != `{"nfInstances":[],"nrfSupportedFeatures":"4001F2FF5FE","validityPeriod":30}` {
		t.Errorf("nothing found: %d %s", w.Code, w.Body)
	}
	n.put(t, 1, "SMF", "")
	w = n.get(uri + "SMF")
	if h := w.Header(); h.Get("Cache-Control") != "max-age=30" || h.Get("Content-Type") != "application/json" || h.Get("ETag") == "" {
		t.Errorf("%v", h)
	}
	etag := w.Header().Get("ETag")
	if w = n.get(uri+"SMF", "If-None-Match", `"x"`, "If-None-Match", etag); w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag || w.Header().Get("Cache-Control") == "" {
		t.Error(w.Code, w.Header())
	}
	n.put(t, 1, "SMF", `,"priority":1`)
	if w = n.get(uri+"SMF", "If-None-Match", etag); w.Code != 200 {
		t.Error(w.Code)
	}
	for path, status := range map[string]int{"/nnrf-disc/v1/nf-instances": 400, uri + "SMF&complex-query=x": 400, "/nnrf-disc/v1/searches/x": 404, "/nnrf-disc/v2/nf-instances": 400} {
		if w = n.get(path); w.Code != status || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestLimits(t *testing.T) {
	n := start(t)
	for i := range 5 {
		n.put(t, i, "SMF", fmt.Sprintf(`,"priority":%d,"x":"%s"`, 9-i, strings.Repeat("x", 30_000)))
	}
	r := n.expect(t, "SMF&limit=2", "43") // the lowest priority value first
	if r.NumNFInstComplete == nil || *r.NumNFInstComplete != 5 {
		t.Errorf("%+v", r)
	}
	r = n.expect(t, "SMF&max-payload-size=2000&limit=5", "43210")
	if r.NumNFInstComplete != nil {
		t.Error("nothing was left out")
	}
	// Each profile has a little over 30 kB.
	for query, want := range map[string]struct{ size, n int }{"": {124, 4}, "&max-payload-size=61": {61, 2}, "&max-payload-size=60": {60, 1},
		"&max-payload-size=1": {1, 0}, "&max-payload-size-ext=95&max-payload-size=1": {95, 3}} {
		w := n.get(uri + "SMF" + query)
		var all result
		_ = json.Unmarshal(w.Body.Bytes(), &all)
		if w.Body.Len() > want.size*1000 || len(all.NFInstances) != want.n {
			t.Errorf("%s: %d bytes, %d instances", query, w.Body.Len(), len(all.NFInstances))
		}
	}
}

func TestPreferred(t *testing.T) {
	tai := func(tac string) string { return `{"plmnId":{"mcc":"001","mnc":"01"},"tac":"` + tac + `"}` }
	smf := func(tac, more string) string {
		return `,"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"internet"}]}],"taiList":[` + tai(tac) + `]}` + more
	}
	n := start(t)
	n.put(t, 1, "SMF", smf("000001", `,"priority":1,"locality":"north"`))
	n.put(t, 2, "SMF", smf("000002", `,"priority":2,"load":50,"locality":"south"`))
	n.put(t, 3, "SMF", smf("000002", `,"priority":2,"load":10`))
	n.put(t, 4, "SMF", smf("000002", ``))
	n.expect(t, "SMF", "1324")
	r := n.expect(t, "SMF&preferred-locality=south", "2134")
	if !r.PreferredSearch["preferredLocalityMatchInd"] || !r.PreferredSearch["otherLocalityInd"] {
		t.Errorf("%v", r.PreferredSearch)
	}
	if r = n.expect(t, "SMF&preferred-locality=west", "1324"); r.PreferredSearch["preferredLocalityMatchInd"] {
		t.Errorf("%v", r.PreferredSearch)
	}
	if r = n.expect(t, "SMF&dnn=internet&preferred-tai="+url.QueryEscape(tai("000002")), "324"); !r.PreferredSearch["preferredTaiMatchInd"] {
		t.Errorf("%v", r.PreferredSearch)
	}
	if r = n.expect(t, "SMF&dnn=internet&preferred-tai="+url.QueryEscape(tai("000009")), "1324"); r.PreferredSearch == nil || r.PreferredSearch["preferredTaiMatchInd"] {
		t.Errorf("%v", r.PreferredSearch)
	}
	n.expect(t, "SMF&preferred-nf-instances="+number(4)+","+number(8), "4") // NOTE 8
	n.expect(t, "SMF&preferred-nf-instances="+number(8), "1324")
}

// What is only preferred, together (§6.2.6.2.6 and table 6.2.3.2.3.1-1).
func TestPreferences(t *testing.T) {
	tai := func(tac string) string {
		return url.QueryEscape(`{"plmnId":{"mcc":"001","mnc":"01"},"tac":"` + tac + `"}`)
	}
	smf := func(tac, info, more string) string {
		area, _ := url.QueryUnescape(tai(tac))
		return `,"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"a"}]}],"taiList":[` + area + `]` + info + `}` + more
	}
	version := func(v string) string {
		return `,"nfServices":[{"serviceInstanceId":"s","serviceName":"x","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"` + v + `"}]}]`
	}
	n := start(t)
	n.put(t, 1, "SMF", smf("000001", `,"pgwFqdn":"p.example"`, `,"locality":"north"`+version("1.1.0")))
	n.put(t, 2, "SMF", smf("000001", `,"vsmfSupportInd":true`, `,"locality":"south"`+version("1.2.0")))
	n.put(t, 3, "SMF", smf("000002", `,"vsmfSupportInd":false`, `,"locality":"south","collocatedNfInstances":[{"nfInstanceId":"`+number(9)+`","nfType":"MB_SMF"}]`))
	is := func(query, want string, ind ...string) {
		t.Helper()
		got := n.expect(t, "SMF&"+query, want).PreferredSearch
		for _, x := range ind {
			name, value, _ := strings.Cut(x, "=")
			if v, there := got[name]; !there || fmt.Sprint(v) != value {
				t.Errorf("%s: %s in %v", query, x, got)
			}
		}
		if len(got) != len(ind) {
			t.Errorf("%s: %v", query, got)
		}
	}
	// NOTE 20: those that fit, or if there are none the others.
	is("preferred-pgw-ind=true", "1", "preferredPgwMatchInd=true")
	is("preferred-pgw-ind=false", "23", "preferredPgwMatchInd=true")
	is("preferred-pgw-ind=true&preferred-locality=south", "1", "preferredPgwMatchInd=true", "preferredLocalityMatchInd=false", "otherLocalityInd=true")
	is("exclude-nfinst-list="+number(1)+"&preferred-pgw-ind=true", "23", "preferredPgwMatchInd=false")
	// NOTE 15: "explicitly indicated support", or those that "not registered" it.
	is("vsmf-support-ind=true", "2")
	is("exclude-nfinst-list="+number(2)+"&vsmf-support-ind=true", "1")
	is("preferred-full-plmn=true", "123", "preferredFullPlmnMatchInd=false")
	is("preferred-collocated-nf-types=MB_SMF", "312", "preferredCollocatedNfTypeInd=false")
	is("preferred-api-versions="+url.QueryEscape(`{"x":">=1.2.0"}`), "213", "preferredApiVersionsMatchInd=true", "otherApiVersionsInd=true")
	is("preferred-api-versions="+url.QueryEscape(`{"x":"^2"}`), "123", "preferredApiVersionsMatchInd=false", "otherApiVersionsInd=true")
	// "candidate matching the higher precedence preference query parameter should have
	// higher priority".
	is("preferred-tai="+tai("000002")+"&preferred-locality=north&preferences-precedence=preferred-locality,preferred-tai", "132",
		"preferredTaiMatchInd=false", "preferredLocalityMatchInd=true", "otherLocalityInd=true")
	is("preferred-tai="+tai("000002")+"&preferred-locality=north", "3", "preferredTaiMatchInd=true", "preferredLocalityMatchInd=false", "otherLocalityInd=true")
	is("preferred-tai="+tai("000002")+"&dnn=none", "", "preferredTaiMatchInd=false")
}

// NOTE 1 and the example of §6.1.6.2.11: A is the backup if C fails, B if it is
// removed as planned.
func TestBackupAMF(t *testing.T) {
	guami := func(id string) string { return `[{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"` + id + `"}]` }
	amf := func(id, more string) string {
		return `,"amfInfo":{"amfRegionId":"00","amfSetId":"000","guamiList":` + guami(id) + more + `}`
	}
	query := "AMF&guami=" + url.QueryEscape(strings.Trim(guami("000003"), "[]"))
	synctest.Test(t, func(t *testing.T) {
		n := start(t)
		n.expect(t, query, "")
		others := func() {
			n.put(t, 1, "AMF", amf("000001", `,"backupInfoAmfFailure":`+guami("000003")))
			n.put(t, 2, "AMF", amf("000002", `,"backupInfoAmfRemoval":`+guami("000003")))
		}
		others()
		n.expect(t, query, "")
		n.put(t, 3, "AMF", amf("000003", ""))
		n.expect(t, query, "3")
		if err := n.store.Remove(number(3), ""); err != nil {
			t.Fatal(err)
		}
		n.expect(t, query, "2")
		n.put(t, 3, "AMF", amf("000003", ""))
		n.expect(t, query, "3")
		// Back, and then without the GUAMI: nobody left with it any more.
		n.put(t, 3, "AMF", amf("000009", ""))
		n.expect(t, query, "")
		n.put(t, 3, "AMF", amf("000003", ""))
		time.Sleep(14 * time.Second)
		others()
		time.Sleep(2 * time.Second)
		n.expect(t, query, "1") // SUSPENDED
		for range 7 {
			time.Sleep(10 * time.Second)
			others()
		}
		if _, there := n.store.Get(number(3)); there {
			t.Fatal("still there")
		}
		n.expect(t, query, "1") // removed
		n.put(t, 4, "AMF", amf("000003", ""))
		n.expect(t, query, "4")
	})
}

// A dead NF is not found any more, and is again after a heartbeat.
func TestSuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t)
		n.put(t, 1, "SMF", "")
		time.Sleep(15*time.Second - 1)
		n.expect(t, "SMF", "1")
		time.Sleep(1)
		synctest.Wait()
		n.expect(t, "SMF", "")
		if _, _, err := n.store.Patch(number(1), "", []byte(`[{"op":"replace","path":"/nfStatus","value":"REGISTERED"}]`), nil); err != nil {
			t.Fatal(err)
		}
		n.expect(t, "SMF", "1")
	})
}

func TestIgnoredIsLoggedOnce(t *testing.T) {
	n := start(t)
	n.put(t, 1, "UPF", "")
	for range 3 {
		n.expect(t, "UPF&hnrf-uri=x", "1")
	}
	if c := strings.Count(n.log.String(), "hnrf-uri"); c != 1 {
		t.Errorf("%d lines: %s", c, n.log)
	}
	for i := range 1000 {
		n.find(t, fmt.Sprintf("UPF&p%d=x", i))
	}
	if c := strings.Count(n.log.String(), "\n"); c > 200 {
		t.Errorf("%d lines", c)
	}
}

func TestManyLeft(t *testing.T) {
	n := start(t)
	for i := range maxLeft + 5 {
		p := &profile.Profile{}
		p.AMF = []profile.AMFInfo{{GUAMIs: []profile.GUAMI{{AMFID: fmt.Sprint(i)}}}}
		n.Event(store.Event{Kind: store.Deregistered, Old: p})
	}
	if len(n.left.amfs) != maxLeft || len(n.left.order) != maxLeft {
		t.Error(len(n.left.amfs), len(n.left.order))
	}
	if n.left.amfs[profile.GUAMI{AMFID: fmt.Sprint(maxLeft)}] != profile.BackupRemoval {
		t.Error("the newest was forgotten")
	}
}

// §5.3.2.2.2: "If the NF Service Consumer is not allowed to discover the NF
// services for the requested NF type [...] 403".
func TestCertificate(t *testing.T) {
	n := start(t)
	n.put(t, 1, "SMF", "")
	inner := n.Handler
	n.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, sbi.WithPeer(r, &sbi.Peer{IDs: []string{number(5)}, Types: []string{"AMF"}}))
	})
	const uri = "/nnrf-disc/v1/nf-instances?target-nf-type=SMF&requester-nf-type="
	for more, status := range map[string]int{"AMF": 200, "PCF": 403, "AMF&requester-nf-instance-id=" + number(5): 200, "AMF&requester-nf-instance-id=" + number(6): 403} {
		if w := n.get(uri + more); w.Code != status {
			t.Error(more, w.Code, w.Body)
		}
	}
	if n.Counters.Refused.Load() != 2 {
		t.Error(n.Counters.Refused.Load())
	}
}
