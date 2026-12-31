package token

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

const issuer = "4947a69a-f61b-4bc1-b9da-47c9c5d14b64"

func newPrivate(t testing.TB) *ecdsa.PrivateKey {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type nrf struct {
	*Service
	http.Handler
	store *store.Store
	key   *ecdsa.PrivateKey
	log   *strings.Builder
}

func start(t testing.TB) *nrf {
	n := &nrf{key: newPrivate(t), log: &strings.Builder{}}
	key, err := newKey(n.key)
	if err != nil {
		t.Fatal(err)
	}
	n.store = store.New(store.Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 5 * time.Second, RemoveAfter: time.Minute,
		PLMNs: []profile.PLMN{{MCC: "001", MNC: "01"}}, Profile: limits, MaxInstances: 100, MaxBytes: 1 << 20, OnEvent: func(store.Event) {}})
	t.Cleanup(n.store.Close)
	n.Service = New(Config{Key: key, Issuer: issuer, Validity: 15 * time.Minute, Get: n.store.Get, All: n.store.All,
		Bodies: &sbi.Bodies{Max: 1 << 20, MaxTotal: 1 << 21}, Log: slog.New(slog.NewTextHandler(n.log, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	n.Handler = sbi.NewRouter(n.API())
	return n
}

var limits = profile.Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

func (n *nrf) put(t testing.TB, i int, typ, more string) {
	t.Helper()
	p, err := profile.Parse([]byte(`{"nfInstanceId":"`+number(i)+`","nfType":"`+typ+`","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]`+more+`}`), limits)
	if err == nil {
		_, _, err = n.store.Put(p, "")
	}
	if err != nil {
		t.Fatal(err)
	}
}

func service(name, more string) string {
	return `{"serviceInstanceId":"` + name + `","serviceName":"` + name + `","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]` + more + `}`
}

func services(s ...string) string { return `,"nfServices":[` + strings.Join(s, ",") + `]` }

func (n *nrf) send(body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	return w
}

// form makes a request of AMF 1 for UDMs, changed by pairs; "" leaves one out.
func form(change ...string) string {
	v := url.Values{"grant_type": {"client_credentials"}, "nfInstanceId": {number(1)}, "nfType": {"AMF"}, "targetNfType": {"UDM"}, "scope": {"nudm-sdm"}}
	for i := 0; i < len(change); i += 2 {
		v.Set(change[i], change[i+1])
	}
	return v.Encode()
}

// verify checks a token as a producer does, by RFC 7515 §5.2 and RFC 7518 §3.4,
// and returns its claims.
func (n *nrf) verify(t testing.TB, token string) (claims map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal(token)
	}
	var raw [3][]byte
	for i, p := range parts {
		var err error
		if raw[i], err = base64.RawURLEncoding.DecodeString(p); err != nil {
			t.Fatal(err)
		}
	}
	var header map[string]string
	if err := json.Unmarshal(raw[0], &header); err != nil || !reflect.DeepEqual(header, map[string]string{"alg": "ES256", "typ": "JWT", "kid": n.Key.ID}) {
		t.Error(header, err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(raw[2]) != 64 || !ecdsa.Verify(&n.key.PublicKey, sum[:], new(big.Int).SetBytes(raw[2][:32]), new(big.Int).SetBytes(raw[2][32:])) {
		t.Error("wrong signature")
	}
	if err := json.Unmarshal(raw[1], &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

type response struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

func read(t testing.TB, w *httptest.ResponseRecorder) (r response) {
	t.Helper()
	// Tables 6.3.4.2.2-3 and -4.
	if h := w.Header(); h.Get("Cache-Control") != "no-store" || h.Get("Pragma") != "no-cache" || h.Get("Content-Type") != "application/json" {
		t.Error(h)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err, w.Body)
	}
	return r
}

func (n *nrf) granted(t testing.TB, body, scope string) map[string]any {
	t.Helper()
	w := n.send(body)
	r := read(t, w)
	if w.Code != 200 || r.TokenType != "Bearer" || r.ExpiresIn != 900 || r.Scope != scope || r.Error != "" {
		t.Fatalf("%s: %d %s", body, w.Code, w.Body)
	}
	c := n.verify(t, r.AccessToken)
	if c["scope"] != scope {
		t.Error(c)
	}
	return c
}

func (n *nrf) refused(t testing.TB, body, code string) {
	t.Helper()
	w := n.send(body)
	if r := read(t, w); w.Code != 400 || r.Error != code || r.Description == "" || r.AccessToken != "" {
		t.Errorf("%.200s: %d %s, want %s", body, w.Code, w.Body, code)
	}
}

// §5.4.2.2.1, §6.3.5.2.3, §6.3.5.2.4.
func TestToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t)
		defer n.store.Close()
		n.put(t, 1, "AMF", "")
		n.put(t, 2, "UDM", services(service("nudm-sdm", ""), service("nudm-uecm", "")))
		c := n.granted(t, form(), "nudm-sdm")
		want := map[string]any{"iss": issuer, "sub": number(1), "aud": "UDM", "scope": "nudm-sdm", "exp": float64(time.Now().Unix() + 900)}
		if !reflect.DeepEqual(c, want) {
			t.Errorf("%v", c)
		}
		// For one NF the audience is an array of IDs (§6.3.5.4.1), and the types are
		// not needed (§6.3.5.2.2).
		c = n.granted(t, form("nfType", "", "targetNfType", "", "targetNfInstanceId", number(2)), "nudm-sdm")
		if !reflect.DeepEqual(c["aud"], []any{number(2)}) {
			t.Error(c)
		}
		// Only what is there, once, and the answer tells it.
		n.granted(t, form("scope", "nudm-uecm nudm-ee nudm-sdm nudm-uecm"), "nudm-uecm nudm-sdm")
		if n.Issued.Load() != 3 || n.Refused.Load() != 0 {
			t.Error(n.Issued.Load(), n.Refused.Load())
		}
		// A missed heartbeat of the producer or consumer changes nothing: it is about
		// who may.
		time.Sleep(16 * time.Second)
		synctest.Wait()
		if i, _ := n.store.Get(number(2)); i.Profile.Status != "SUSPENDED" {
			t.Fatal(i.Profile.Status)
		}
		n.granted(t, form(), "nudm-sdm")
	})
}

// The example of §6.3.5.2.2, and what a request names is in the claims.
func TestClaims(t *testing.T) {
	n := start(t)
	const own, other = `{"mcc":"123","mnc":"456"}`, `{"mcc":"321","mnc":"654"}`
	const set, serviceSet = "set1.udmset.5gc.mnc654.mcc321", "set1.snudm-sdm.x.5gc.mnc654.mcc321"
	n.put(t, 1, "AMF", `,"plmnList":[`+own+`]`)
	n.put(t, 2, "UDM", `,"plmnList":[`+other+`],"nfSetIdList":["`+set+`"],"sNssais":[{"sst":1,"sd":"A08923"}],"nsiList":["Slice B, instance 2"],"allowedPlmns":[`+own+`]`+
		services(service("nudm-sdm", `,"nfServiceSetIdList":["`+serviceSet+`"]`), service("nudm-uecm", ""), service("nudm-ueau", "")))
	example := "grant_type=client_credentials&nfInstanceId=" + number(1) + "&nfType=AMF&targetNfType=UDM&scope=nudm-sdm+nudm-uecm+nudm-ueau" +
		"&requesterPlmn=%7B%22mcc%22%3A%22123%22%2C%22mnc%22%3A%22456%22%7D&targetPlmn=%7B%22mcc%22%3A%22321%22%2C%22mnc%22%3A%22654%22%7D" +
		"&targetSnssaiList=%5B%7B%22sst%22%3A1%2C%22sd%22%3A%22A08923%22%7D%2C%7B%22sst%22%3A2%7D%5D&targetNsiList=Slice+A%2C+instance+1&targetNsiList=Slice+B%2C+instance+2"
	c := n.granted(t, example, "nudm-sdm nudm-uecm nudm-ueau")
	delete(c, "exp")
	want := map[string]any{"iss": issuer, "sub": number(1), "aud": "UDM", "scope": "nudm-sdm nudm-uecm nudm-ueau",
		"consumerPlmnId": map[string]any{"mcc": "123", "mnc": "456"}, "producerPlmnId": map[string]any{"mcc": "321", "mnc": "654"},
		"producerSnssaiList": []any{map[string]any{"sst": 1., "sd": "A08923"}}, "producerNsiList": []any{"Slice B, instance 2"}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("%v", c)
	}
	if c = n.granted(t, form("targetNfSetId", set), "nudm-sdm"); c["producerNfSetId"] != set {
		t.Error(c)
	}
	// "if the audience contains an NF type"
	if c = n.granted(t, form("targetNfSetId", set, "targetNfInstanceId", number(2)), "nudm-sdm"); c["producerNfSetId"] != nil {
		t.Error(c)
	}
	c = n.granted(t, form("targetNfServiceSetId", serviceSet, "scope", "nudm-sdm nudm-uecm"), "nudm-sdm")
	if c["producerNfServiceSetId"] != serviceSet {
		t.Error(c)
	}
	for _, x := range [][]string{{"targetPlmn", own}, {"targetSnpn", `{"mcc":"321","mnc":"654","nid":"00000000001"}`}, {"targetNfSetId", "x"},
		{"targetNfServiceSetId", "x"}, {"targetSnssaiList", `[{"sst":2}]`}, {"targetNsiList", "x"}, {"targetNfInstanceId", number(3)}} {
		n.refused(t, form(x...), "invalid_scope")
	}
}

// RFC 6749 §3.2, §3.3, §5.2, and the conditions of table 6.3.5.2.2-1.
func TestInvalid(t *testing.T) {
	n := start(t)
	n.put(t, 1, "AMF", "")
	n.put(t, 2, "UDM", services(service("nudm-sdm", "")))
	for _, tt := range []struct{ body, code string }{
		{"", "invalid_request"},
		{form("grant_type", ""), "invalid_request"},
		{form("grant_type", "authorization_code"), "unsupported_grant_type"},
		{form("nfInstanceId", ""), "invalid_request"},
		{form("nfInstanceId", "amf"), "invalid_request"},
		{form("nfType", ""), "invalid_request"},
		{form("targetNfType", ""), "invalid_request"},
		{form("scope", ""), "invalid_scope"},
		{form("scope", "nudm-sdm  nudm-uecm"), "invalid_scope"},
		{form("scope", `nudm-sdm "`), "invalid_scope"},
		{form("scope", "nudm-ee"), "invalid_scope"},
		{form("targetNfType", "SMF"), "invalid_scope"},
		{form("targetNfInstanceId", "x"), "invalid_request"},
		{form("requesterPlmn", "x"), "invalid_request"},
		{form("requesterPlmn", `{"mcc":"001"}`), "invalid_request"},
		{form("requesterPlmn", `{"mcc":"001","mnc":"01"}`, "requesterPlmnList", `[{"mcc":"001","mnc":"01"}]`), "invalid_request"},
		{form("targetSnssaiList", `{"sst":1}`), "invalid_request"},
		{form("targetSnssaiList", "["+strings.Repeat(`{"sst":1},`, 100)+`{"sst":1}]`), "invalid_request"},
		{form("hnrfAccessTokenUri", "http://192.0.2.9/oauth2/token"), "invalid_request"}, // we do not ask another NRF
		{form("sourceNfInstanceId", number(2)), "invalid_request"},                       // not a DCCF
		{form() + "&scope=nudm-uecm", "invalid_request"},
		{form() + "&nfType=%zz", "invalid_request"},
		{form() + strings.Repeat("&targetNsiList=a", 101), "invalid_request"},
		{form("scope", manyScopes(101)), "invalid_scope"},
	} {
		n.refused(t, tt.body, tt.code)
	}
	// Unknown parameters are ignored, and those without a value.
	n.granted(t, form("x", "y", "client_id", "z", "requesterPlmn", "", "targetPlmn", "", "scope", "nudm-sdm "+manyScopes(99)), "nudm-sdm")

	for _, tt := range []struct {
		body, header, value string
		status              int
	}{
		{form(), "Content-Type", "application/json", 415},
		{form(), "Content-Encoding", "br", 415},
		{form() + "&x=" + strings.Repeat("y", maxRequest), "X", "", 413},
	} {
		if w := n.send(tt.body, tt.header, tt.value); w.Code != tt.status || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Error(tt.header, w.Code, w.Body)
		}
	}
	// A 400 is always an AccessTokenErr: ProblemDetails "shall only be returned by an
	// SCP or SEPP".
	if w := n.send("x", "Content-Encoding", "gzip"); w.Code != 400 || read(t, w).Error != "invalid_request" {
		t.Error(w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	if n.ServeHTTP(w, httptest.NewRequest("GET", "/oauth2/token?"+form(), nil)); w.Code != 501 {
		t.Error("GET:", w.Code)
	}
	w = httptest.NewRecorder()
	if n.ServeHTTP(w, httptest.NewRequest("POST", "/oauth2/token/x", nil)); w.Code != 404 {
		t.Error("below it:", w.Code)
	}
}

func manyScopes(n int) string {
	var s []string
	for i := range n {
		s = append(s, fmt.Sprintf("s%d", i))
	}
	return strings.Join(s, " ")
}

// TS 33.501 §13.4.1.1.2: the consumer is registered, and what it tells matches its
// profile. Otherwise invalid_client (TS 29.510 §5.4.2.2.1).
func TestConsumer(t *testing.T) {
	n := start(t)
	n.put(t, 1, "AMF", `,"fqdn":"amf.example","sNssais":[{"sst":1}]`)
	n.put(t, 2, "UDM", services(service("nudm-sdm", "")))
	const own = `{"mcc":"001","mnc":"01"}`
	n.granted(t, form("requesterFqdn", "AMF.example", "requesterPlmnList", "["+own+"]", "requesterSnssaiList", `[{"sst":1}]`), "nudm-sdm")
	for _, x := range [][]string{{"nfInstanceId", number(9)}, {"nfType", "SMF"}, {"requesterFqdn", "smf.example"}, {"requesterPlmn", `{"mcc":"999","mnc":"70"}`},
		{"requesterPlmnList", `[` + own + `,{"mcc":"999","mnc":"70"}]`}, {"requesterSnssaiList", `[{"sst":1},{"sst":2}]`},
		{"requesterSnpnList", `[{"mcc":"001","mnc":"01","nid":"00000000001"}]`}} {
		n.refused(t, form(x...), "invalid_client")
	}
	if err := n.store.Remove(number(1), ""); err != nil {
		t.Fatal(err)
	}
	n.refused(t, form(), "invalid_client")
}

// §6.3.5.2.2 NOTE 3 and §6.1.6.2.3 NOTE 11.
func TestAllowed(t *testing.T) {
	const ops = `,"allowedOperationsPerNfType":`
	for _, tt := range []struct {
		name, udm, scope string
		want             string // "" is refused
	}{
		{"no rules", services(service("nudm-sdm", "")), "nudm-sdm nudm-sdm:x:read", "nudm-sdm"},
		{"NF allows another type", `,"allowedNfTypes":["SMF"]` + services(service("nudm-sdm", "")), "nudm-sdm", ""},
		{"service prevails", `,"allowedNfTypes":["SMF"]` + services(service("nudm-sdm", `,"allowedNfTypes":["AMF"]`), service("nudm-uecm", "")), "nudm-sdm nudm-uecm", "nudm-sdm"},
		{"domain", `,"allowedNfDomains":["smf\\.example"]` + services(service("nudm-sdm", "")), "nudm-sdm", ""},
		{"PLMN", `,"plmnList":[{"mcc":"999","mnc":"70"}],"allowedPlmns":[{"mcc":"999","mnc":"71"}]` + services(service("nudm-sdm", "")), "nudm-sdm", ""},
		{"slice", `,"allowedNssais":[{"sst":2}]` + services(service("nudm-sdm", "")), "nudm-sdm", ""},
		{"operations of the type", services(service("nudm-sdm", ops+`{"AMF":["nudm-sdm","nudm-sdm:x:read"],"SMF":["nudm-sdm:y:read"]}`)), "nudm-sdm:x:read nudm-sdm:y:read nudm-sdm", "nudm-sdm:x:read nudm-sdm"},
		{"only an operation", services(service("nudm-sdm", ops+`{"AMF":["nudm-sdm:x:read"]}`)), "nudm-sdm nudm-sdm:x:read", "nudm-sdm:x:read"},
		{"type not listed", services(service("nudm-sdm", ops+`{"SMF":["nudm-sdm"]}`)), "nudm-sdm", ""},
		{"instance", services(service("nudm-sdm", `,"allowedOperationsPerNfInstance":{"`+number(1)+`":["nudm-sdm"]}`)), "nudm-sdm", "nudm-sdm"},
		{"another instance", services(service("nudm-sdm", `,"allowedOperationsPerNfInstance":{"`+number(7)+`":["nudm-sdm"]}`)), "nudm-sdm", ""},
		{"allowed operations but not the type", services(service("nudm-sdm", `,"allowedNfTypes":["SMF"]`+ops+`{"AMF":["nudm-sdm"]}`)), "nudm-sdm", ""},
	} {
		n := start(t)
		n.put(t, 1, "AMF", `,"fqdn":"amf.example","sNssais":[{"sst":1}]`)
		n.put(t, 2, "UDM", tt.udm)
		if tt.want == "" {
			t.Log(tt.name)
			n.refused(t, form("scope", tt.scope), "invalid_scope")
			n.refused(t, form("scope", tt.scope, "targetNfInstanceId", number(2)), "invalid_scope")
			continue
		}
		n.granted(t, form("scope", tt.scope), tt.want)
	}
}

// TS 33.501 §X.2 steps 7 to 9: a DCCF asks for a source NF, and both have to be
// allowed.
func TestSource(t *testing.T) {
	n := start(t)
	n.put(t, 1, "DCCF", "")
	n.put(t, 2, "UDM", services(service("nudm-ee", `,"allowedNfTypes":["DCCF","NWDAF"]`), service("nudm-sdm", `,"allowedNfTypes":["DCCF"]`)))
	n.put(t, 3, "NWDAF", "")
	ask := func(source string) string {
		return form("nfType", "DCCF", "scope", "nudm-ee nudm-sdm", "sourceNfInstanceId", source)
	}
	if c := n.granted(t, ask(number(3)), "nudm-ee"); c["sub"] != number(1) || c["sourceNfInstanceId"] != number(3) {
		t.Error(c)
	}
	n.refused(t, ask(number(4)), "invalid_client")
}

// Neither a token nor a key is ever logged, a refusal is a warning once, and the
// answer does not tell why.
func TestLog(t *testing.T) {
	n := start(t)
	n.put(t, 1, "AMF", "")
	n.put(t, 2, "UDM", `,"allowedNfTypes":["SMF"]`+services(service("nudm-sdm", "")))
	n.refused(t, form(), "invalid_scope")
	n.refused(t, form(), "invalid_scope")
	if l := n.log.String(); strings.Count(l, "level=WARN") != 1 || strings.Count(l, "why=allowedNfTypes") != 2 {
		t.Error(l)
	}
	known, unknown := n.send(form()).Body.String(), n.send(form("targetNfType", "PCF")).Body.String()
	if known != unknown {
		t.Error("the answer tells that the NF exists:", known, unknown)
	}
	n.put(t, 2, "UDM", services(service("nudm-sdm", "")))
	token := read(t, n.send(form())).AccessToken
	for _, part := range strings.Split(token, ".") {
		if part == "" || strings.Contains(n.log.String(), part) {
			t.Error("a part of the token is in the log")
		}
	}
	for i := range 300 {
		n.refused(t, form("scope", fmt.Sprintf("s%d", i)), "invalid_scope")
	}
	if c := strings.Count(n.log.String(), "level=WARN"); c != 200 || len(n.warned) != 200 {
		t.Error("warnings without end:", c)
	}
}

func write(t testing.TB, mode os.FileMode, blocks ...*pem.Block) string {
	t.Helper()
	var b []byte
	for _, x := range blocks {
		b = append(b, pem.EncodeToMemory(x)...)
	}
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, b, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // without the umask
		t.Fatal(err)
	}
	return path
}

func block(t testing.TB, typ string, key any) *pem.Block {
	b, err := x509.MarshalPKCS8PrivateKey(key)
	if k, ok := key.(*ecdsa.PrivateKey); ok && typ == "EC PRIVATE KEY" {
		b, err = x509.MarshalECPrivateKey(k)
	}
	if err != nil {
		t.Fatal(err)
	}
	return &pem.Block{Type: typ, Bytes: b}
}

func TestLoadKey(t *testing.T) {
	k := newPrivate(t)
	good := block(t, "PRIVATE KEY", k)
	for _, path := range []string{write(t, 0o600, good), write(t, 0o400, good),
		write(t, 0o600, &pem.Block{Type: "EC PARAMETERS", Bytes: []byte{6}}, block(t, "EC PRIVATE KEY", k))} {
		if got, err := LoadKey(path); err != nil || !got.private.Equal(k) || len(got.ID) != 16 {
			t.Error(err)
		}
	}
	// A file of another user, such as root with LoadCredential of systemd, may be
	// read by its group: that is how we get it. Only root can try this.
	if os.Geteuid() == 0 {
		for mode, ok := range map[os.FileMode]bool{0o440: true, 0o640: true, 0o444: false, 0o660: false} {
			path := write(t, mode, good)
			if err := os.Chown(path, 65534, 65534); err != nil {
				t.Skip(err)
			}
			if _, err := LoadKey(path); (err == nil) != ok {
				t.Errorf("of another user, %o: %v", mode, err)
			}
		}
	}
	// "The key file must not be readable by others; refuse to start if it is."
	for _, mode := range []os.FileMode{0o640, 0o604, 0o620, 0o602, 0o644} {
		if _, err := LoadKey(write(t, mode, good)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Errorf("%o: %v", mode, err)
		}
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"P-384": write(t, 0o600, block(t, "PRIVATE KEY", p384)), "RSA": write(t, 0o600, block(t, "PRIVATE KEY", r)),
		"public": write(t, 0o600, &pem.Block{Type: "PUBLIC KEY", Bytes: []byte("SECRET")}), "damaged": write(t, 0o600, &pem.Block{Type: "PRIVATE KEY", Bytes: []byte("SECRET")}),
		"empty": write(t, 0o600), "none": filepath.Join(t.TempDir(), "none"), "directory": t.TempDir(),
	} {
		if got, err := LoadKey(path); got != nil || err == nil || strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "U0VD") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Every signature is 64 octets, also if R or S starts with zeros.
func TestSignatureLength(t *testing.T) {
	n := start(t)
	for range 1000 {
		s, err := n.Key.Sign(map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		n.verify(t, s)
	}
}

// Whatever is sent, there is an answer with the right headers, and a token only
// for a registered NF and scopes that are offered to it.
func FuzzToken(f *testing.F) {
	n := start(f)
	n.Log = slog.New(slog.DiscardHandler)
	n.put(f, 1, "AMF", "")
	n.put(f, 2, "UDM", services(service("nudm-sdm", ""), service("nudm-uecm", `,"allowedNfTypes":["SMF"]`)))
	f.Add(form())
	f.Add(form("scope", "nudm-uecm nudm-sdm", "targetNfInstanceId", number(2), "targetSnssaiList", `[{"sst":1}]`, "targetPlmn", `{"mcc":"001","mnc":"01"}`))
	f.Add(form("requesterPlmnList", `[{"mcc":"001","mnc":"01"}]`, "requesterSnssaiList", `[{"sst":1,"sd":"000001"}]`, "requesterFqdn", "a.b", "targetNsiList", "x"))
	f.Add("grant_type=%&&=;&scope")
	f.Fuzz(func(t *testing.T, body string) {
		w := n.send(body)
		if w.Code == 413 {
			return
		}
		r := read(t, w)
		switch w.Code {
		case 200:
			c := n.verify(t, r.AccessToken)
			if c["sub"] != number(1) || c["scope"] != "nudm-sdm" || c["iss"] != issuer {
				t.Error(c)
			}
			if a, _ := json.Marshal(c["aud"]); string(a) != `"UDM"` && string(a) != `["`+number(2)+`"]` {
				t.Error(c)
			}
		case 400:
			if r.Error == "" || r.AccessToken != "" || strings.ContainsAny(r.Description, "\"\\\n") {
				t.Error(w.Body)
			}
		default:
			t.Error(w.Code)
		}
	})
}

// §5.4.2.2.1: what does not match the certificate is refused "with "400 Bad
// Request" status code, and "error" attribute set to "invalid_client"".
func TestCertificate(t *testing.T) {
	n := start(t)
	n.put(t, 1, "AMF", "")
	n.put(t, 2, "UDM", services(service("nudm-sdm", "")))
	inner, peer := n.Handler, &sbi.Peer{IDs: []string{number(1)}, Types: []string{"AMF"}}
	n.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { inner.ServeHTTP(w, sbi.WithPeer(r, peer)) })
	n.granted(t, form(), "nudm-sdm")
	peer = &sbi.Peer{IDs: []string{number(3)}, Types: []string{"AMF"}}
	n.refused(t, form(), "invalid_client")
	peer = &sbi.Peer{IDs: []string{number(1)}, Types: []string{"SMF"}}
	n.refused(t, form(), "invalid_client")
	n.refused(t, form("nfType", "", "targetNfType", "", "targetNfInstanceId", number(2)), "invalid_client")
	peer = &sbi.Peer{Types: []string{"SCP"}}
	n.granted(t, form(), "nudm-sdm")
}
