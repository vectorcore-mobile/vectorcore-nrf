package mgmt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/disc"
	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
	"vectorcore-nrf/internal/subs"
	"vectorcore-nrf/internal/token"
)

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type nrf struct {
	Source
	http.Handler
}

var limits = profile.Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

// likeOpen5GS refuses NF_PROFILE_CHANGED with 400.
const likeOpen5GS = -1

// newNRF makes everything but the servers. status answers the notifications; 0
// is no answer.
func newNRF(t testing.TB, status *atomic.Int32) *nrf {
	plmns := []profile.PLMN{{MCC: "001", MNC: "01"}}
	log := slog.New(slog.DiscardHandler)
	n := &nrf{Source: Source{Version: "1.2.3", BuildDate: "today", StartedAt: time.Now(), SBI: &sbi.Server{},
		Events: logs.NewRing[Event](5), Logs: logs.NewRing[logs.Entry](2)}}
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		code := int(status.Load())
		switch code {
		case 0:
			return nil, io.ErrUnexpectedEOF
		case likeOpen5GS:
			code = 204
			if strings.Contains(string(b), "NF_PROFILE_CHANGED") {
				code = 400
			}
		}
		return &http.Response{StatusCode: code, Body: http.NoBody, Request: r}, nil
	})}
	var err error
	n.Subs, err = subs.New(subs.Config{APIRoot: "http://192.0.2.10:7777", PLMNs: plmns, Validity: time.Hour, MaxSubscriptions: 30, MaxBytes: 4096,
		MaxDepth: 16, LoadChange: 10, Grace: time.Minute, Timeout: 5 * time.Second, RetryMax: 8 * time.Second, PingInterval: time.Minute,
		StateFile: filepath.Join(t.TempDir(), "nrf.json"), InstanceID: number(0), Client: client, Log: log,
		Find: func(id string) (*profile.Profile, bool) { i, ok := n.Store.Get(id); return i.Profile, ok }})
	if err != nil {
		t.Fatal(err)
	}
	n.Discovery = disc.New(disc.Config{All: func() []store.Instance { return n.Store.All() }, PLMNs: plmns, Validity: 30, Log: log})
	n.Store = store.New(store.Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 5 * time.Second, RemoveAfter: time.Minute,
		PLMNs: plmns, Profile: limits, MaxInstances: 100, MaxBytes: 1 << 20, OnEvent: func(e store.Event) {
			n.Subs.Event(e)
			n.Discovery.Event(e)
			if x, ok := NewEvent(e); ok {
				n.Events.Add(x)
			}
		}})
	n.Tokens = token.New(token.Config{Get: n.Store.Get, All: n.Store.All, Log: log})
	n.Handler = Handler(n.Source)
	return n
}

func (n *nrf) stop() {
	n.Store.Close()
	n.Subs.Close()
}

func (n *nrf) put(t testing.TB, i int, typ, more string) {
	t.Helper()
	p, err := profile.Parse([]byte(`{"nfInstanceId":"`+number(i)+`","nfType":`+typ+`,"nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]`+more+`}`), limits)
	if err == nil {
		_, _, err = n.Store.Put(p, "")
	}
	if err != nil {
		t.Fatal(err)
	}
}

func (n *nrf) ask(method, path string) (int, string) {
	w := httptest.NewRecorder()
	n.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w.Code, w.Body.String()
}

func read[T any](t testing.TB, n *nrf, path string) (v T) {
	t.Helper()
	code, body := n.ask("GET", BasePath+path)
	if err := json.Unmarshal([]byte(body), &v); code != 200 || err != nil {
		t.Fatalf("%s: %d %s %v", path, code, body, err)
	}
	return v
}

const services = `,"nfServices":[{"serviceInstanceId":"a","serviceName":"nsmf-pdusession","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}]`

func TestInstances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNRF(t, new(atomic.Int32))
		defer n.stop()
		if x := read[Instances](t, n, "/instances"); x.Total != 0 || x.Instances == nil {
			t.Errorf("%+v", x)
		}
		n.put(t, 1, `"SMF"`, services+`,"allowedNfDomains":["(?=x)y"],"vendor":{"a":1}`)
		time.Sleep(4 * time.Second)
		for i := 2; i <= 5; i++ {
			n.put(t, i, `"UDM"`, "")
		}
		x := read[Instances](t, n, "/instances?limit=2&offset=1")
		if x.Total != 5 || len(x.Instances) != 2 || x.Instances[0].ID != number(2) {
			t.Errorf("%+v", x)
		}
		x = read[Instances](t, n, "/instances?type=SMF")
		if i := x.Instances[0]; x.Total != 1 || i.SecondsLeft != 11 || i.Heartbeat != 10 || i.Services[0] != "nsmf-pdusession" ||
			!i.Due.Equal(time.Now().Add(11*time.Second)) || !i.LastContact.Equal(time.Now().Add(-4*time.Second)) {
			t.Errorf("%+v", x)
		}
		d := read[InstanceDetail](t, n, "/instances/"+number(1))
		if d.ETag == "" || len(d.Unreadable) != 1 || !strings.Contains(string(d.Profile), `"vendor":{"a":1}`) {
			t.Errorf("%+v", d)
		}
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if x = read[Instances](t, n, "/instances?status=SUSPENDED"); x.Total != 1 || x.Instances[0].SecondsLeft != 60 {
			t.Errorf("%+v", x)
		}
		st := read[Status](t, n, "/status")
		if st.Instances.Total != 5 || st.Instances.Registered != 4 || st.Instances.ProfileBytes == 0 || st.InstanceID != number(0) || st.Version != "1.2.3" {
			t.Errorf("%+v", st)
		}
		for path, want := range map[string]int{"/instances/" + number(9): 404, "/instances?limit=0": 422, "/instances?limit=1001": 422,
			"/instances?offset=-1": 422, "/subscriptions?limit=x": 422, "/nothing": 404} {
			if code, body := n.ask("GET", BasePath+path); code != want {
				t.Error(path, code, body)
			}
		}
	})
}

func TestReadOnly(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	n.put(t, 1, `"SMF"`, "")
	_, body := n.ask("GET", BasePath+"/openapi.json")
	var api struct{ Paths map[string]map[string]any }
	if err := json.Unmarshal([]byte(body), &api); err != nil || len(api.Paths) != 9 {
		t.Fatal(err, len(api.Paths))
	}
	for path, methods := range api.Paths {
		if len(methods) != 1 || methods["get"] == nil {
			t.Error(path, methods)
		}
		for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			if code, _ := n.ask(m, strings.Replace(path, "{id}", number(1), 1)); code != 405 {
				t.Error(m, path, code)
			}
		}
	}
}

func TestSubscriptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var status atomic.Int32
		n := newNRF(t, &status)
		defer n.stop()
		if x := read[Subscriptions](t, n, "/subscriptions"); x.Total != 0 || x.Subscriptions == nil {
			t.Errorf("%+v", x)
		}
		id, _, err := n.Subs.Subscribe([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/notify","reqNfType":"AMF","subscrCond":{"nfType":"SMF"}}`), func(string, string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		one := func() Subscription {
			t.Helper()
			x := read[Subscriptions](t, n, "/subscriptions")
			if x.Total != 1 || len(x.Subscriptions) != 1 {
				t.Fatalf("%+v", x)
			}
			return x.Subscriptions[0]
		}
		if s := one(); s.ID != id || s.URI != "http://192.0.2.9/notify" || s.Requester != "AMF" || s.Last != nil || s.SecondsLeft < 3598 ||
			!strings.Contains(string(s.Data), `"subscrCond":{"nfType":"SMF"}`) {
			t.Errorf("%+v", s)
		}
		// Not reached: it waits, with the reason.
		n.put(t, 1, `"SMF"`, "")
		synctest.Wait()
		if s := one(); s.Pending != 1 || s.Last == nil || s.Last.Status != 0 || s.Last.Error != "unexpected EOF" || s.Last.Event != "NF_REGISTERED" || s.Last.NF != number(1) {
			t.Errorf("%+v %+v", s, s.Last)
		}
		if st := read[Status](t, n, "/status").Subscriptions; st != (SubscriptionStatus{Total: 1, Pending: 1, Failed: 1}) {
			t.Errorf("%+v", st)
		}
		status.Store(503)
		time.Sleep(time.Second)
		synctest.Wait()
		if s := one(); s.Pending != 1 || s.Last.Status != 503 || s.Last.Error != "" {
			t.Errorf("%+v %+v", s, s.Last)
		}
		status.Store(204)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if s := one(); s.Pending != 0 || s.Last.Status != 204 || !s.Last.Time.Equal(time.Now()) {
			t.Errorf("%+v %+v", s, s.Last)
		}
		status.Store(404)
		n.put(t, 1, `"SMF"`, `,"priority":3`)
		synctest.Wait()
		if st := read[Status](t, n, "/status").Subscriptions; st != (SubscriptionStatus{Total: 1, Delivered: 1, Refused: 1, Failed: 2}) {
			t.Errorf("%+v", st)
		}
		if one().OnlyBasic {
			t.Error("fallback without a reason")
		}
		status.Store(likeOpen5GS)
		n.put(t, 1, `"SMF"`, `,"priority":4`)
		synctest.Wait()
		if s := one(); !s.OnlyBasic || s.Last.Event != "NF_REGISTERED" {
			t.Errorf("%+v %+v", s, s.Last)
		}
		if x := read[Subscriptions](t, n, "/subscriptions?offset=5"); x.Total != 1 || len(x.Subscriptions) != 0 {
			t.Errorf("%+v", x)
		}
	})
}

func TestEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNRF(t, new(atomic.Int32))
		defer n.stop()
		expect := func(want string) {
			t.Helper()
			var got []string
			for _, e := range read[[]Event](t, n, "/events") {
				got = append(got, strings.TrimSpace(e.Event+" "+e.NF[35:]+" "+e.Before))
			}
			if strings.Join(got, ", ") != want {
				t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
			}
		}
		if _, body := n.ask("GET", BasePath+"/events"); strings.TrimSpace(body) != "[]" {
			t.Error(body)
		}
		n.put(t, 1, `"SMF"`, `,"load":1`)
		n.put(t, 1, `"SMF"`, `,"load":50`)
		n.put(t, 1, `"SMF"`, `,"load":50,"priority":1`)
		n.put(t, 2, `"SMF"`, "")
		if err := n.Store.Remove(number(2), ""); err != nil {
			t.Fatal(err)
		}
		expect("registered 1, changed 1, registered 2, deregistered 2")
		time.Sleep(75 * time.Second)
		synctest.Wait()
		expect("changed 1, registered 2, deregistered 2, status 1 REGISTERED, removed 1") // the last 5
	})
}

func TestExplain(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	n.put(t, 1, `"SMF"`, services)
	n.put(t, 2, `"SMF"`, services+`,"allowedNfTypes":["PCF"]`)
	n.put(t, 3, `"SMF"`, services+`,"locality":"x","sNssais":[{"sst":2}]`)
	n.put(t, 4, `"UDM"`, "")
	x := read[Explanation](t, n, "/discovery/explain?target-nf-type=SMF&requester-nf-type=AMF&foo=1&snssais=%5B%7B%22sst%22:1%7D%5D")
	if x.Matching != 1 || x.Returned != 1 || x.OtherTypes != 1 || len(x.Ignored) != 1 || x.GUAMI != "" || x.Truncated || len(x.NFs) != 3 {
		t.Fatalf("%+v", x)
	}
	if a, b, c := x.NFs[0], x.NFs[1], x.NFs[2]; !a.Returned || a.ID != number(1) || !a.Services[0].Returned || b.Returned || b.Reason != "allowedNfTypes" ||
		c.Reason != "snssais" || c.Services[0].Returned || c.Services[0].Reason != "nf" {
		t.Errorf("%+v", x)
	}
	code, body := n.ask("GET", BasePath+"/discovery/explain?target-nf-type=SMF")
	if code != 400 || !strings.Contains(body, "MANDATORY_QUERY_PARAM_MISSING") || !strings.Contains(body, "requester-nf-type") {
		t.Error(code, body)
	}
	guami := "%7B%22plmnId%22:%7B%22mcc%22:%22001%22,%22mnc%22:%2201%22%7D,%22amfId%22:%22000001%22%7D"
	if x = read[Explanation](t, n, "/discovery/explain?target-nf-type=AMF&requester-nf-type=SMF&guami="+guami); x.GUAMI != "serving" || x.NFs == nil {
		t.Errorf("%+v", x)
	}
}

// What an NF says must not break the format, or make ever more time series.
func TestMetrics(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	n.put(t, 1, `"SMF"`, "")
	n.put(t, 2, `"SMF"`, "")
	n.put(t, 3, `"x\"} 1\nevil 1"`, "")
	n.put(t, 4, `"MY_NF"`, "")
	n.Discovery.API().Routes[0].Handler(httptest.NewRecorder(), httptest.NewRequest("GET", "/?target-nf-type=SMF&requester-nf-type=AMF", nil))
	n.Discovery.API().Routes[0].Handler(httptest.NewRecorder(), httptest.NewRequest("GET", "/?target-nf-type=UPF&requester-nf-type=AMF", nil))
	n.Discovery.API().Routes[0].Handler(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	_, body := n.ask("GET", "/metrics")
	for _, want := range []string{`nrf_build_info{version="1.2.3"} 1`, `nrf_nf_instances{type="SMF",status="REGISTERED"} 2`, `nrf_nf_instances{type="other",status="REGISTERED"} 2`,
		`nrf_discoveries_total{result="found"} 1`, `nrf_discoveries_total{result="empty"} 1`, `nrf_discoveries_total{result="refused"} 1`, `nrf_subscriptions 0`} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
	line := regexp.MustCompile(`^(# (HELP|TYPE) nrf_\w+ .+|nrf_\w+(\{\w+="[\w.]*"(,\w+="[\w.]*")*\})? \d+)$`)
	for l := range strings.Lines(body) {
		if !line.MatchString(strings.TrimSuffix(l, "\n")) {
			t.Errorf("bad line %q", l)
		}
	}
}

// The manual has every path and every metric, and no others.
func TestManual(t *testing.T) {
	b, err := os.ReadFile("../../docs/manual.md")
	if err != nil {
		t.Fatal(err)
	}
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	_, metrics := n.ask("GET", "/metrics")
	_, openapi := n.ask("GET", BasePath+"/openapi.json")
	sorted := func(all [][]string) string {
		var x []string
		for _, m := range all {
			x = append(x, m[1])
		}
		slices.Sort(x)
		return strings.Join(slices.Compact(x), " ")
	}
	names := sorted(regexp.MustCompile(`(?m)^# TYPE (\S+)`).FindAllStringSubmatch(metrics, -1))
	if got := sorted(regexp.MustCompile("(?m)^\\| `(nrf_[a-z_]+)`").FindAllStringSubmatch(string(b), -1)); got != names || names == "" {
		t.Errorf("metrics:\n%s\nmanual:\n%s", names, got)
	}
	paths := sorted(regexp.MustCompile(`"/api/v1(/[^"]+)":`).FindAllStringSubmatch(openapi, -1))
	if got := sorted(regexp.MustCompile("(?m)^\\| `(/[^`]+)`").FindAllStringSubmatch(string(b), -1)); got != paths || paths == "" {
		t.Errorf("paths:\n%s\nmanual:\n%s", paths, got)
	}
}

// The public key is there, and the private one nowhere.
func TestTokenKey(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	if code, _ := n.ask("GET", BasePath+"/token-key"); code != 404 {
		t.Error("without a key:", code)
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if n.Tokens.Key, err = token.LoadKey(path); err != nil {
		t.Fatal(err)
	}
	n.Tokens.Issued.Add(2)
	n.Tokens.Refused.Add(1)
	k := read[TokenKey](t, n, "/token-key")
	block, rest := pem.Decode([]byte(k.PEM))
	if block == nil || len(rest) != 0 {
		t.Fatal(k)
	}
	public, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil || !private.PublicKey.Equal(public) || k.Algorithm != "ES256" || k.ID != n.Tokens.Key.ID {
		t.Error(k, err)
	}
	if st := read[Status](t, n, "/status").AccessTokens; st != (TokenStatus{true, 2, 1}) {
		t.Errorf("%+v", st)
	}
	if _, m := n.ask("GET", "/metrics"); !strings.Contains(m, `nrf_access_tokens_total{result="issued"} 2`) || !strings.Contains(m, `{result="refused"} 1`) {
		t.Error(m)
	}
}

func TestLogs(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	log := slog.New(logs.Handler(n.Logs, slog.LevelInfo))
	for i := range 3 {
		log.Warn("m", "i", i)
	}
	if l := read[[]LogLine](t, n, "/logs"); len(l) != 2 || l[1].Level != "WARN" || l[1].Fields[0] != (LogField{"i", "2"}) {
		t.Errorf("%+v", l)
	}
}

func TestServer(t *testing.T) {
	n := newNRF(t, new(atomic.Int32))
	defer n.stop()
	s, err := Start("127.0.0.1:0", n, Limits{time.Second, time.Second, time.Second}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"/api/v1/health": 200, "/metrics": 200, "/nnrf-nfm/v1/nf-instances": 404} { // no 5GC APIs here
		r, err := http.Get("http://" + s.Addr() + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != want {
			t.Error(path, r.StatusCode)
		}
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Error(err)
	}
}
