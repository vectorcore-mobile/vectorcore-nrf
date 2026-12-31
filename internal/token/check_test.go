package token

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
)

// protected is an NRF whose nnrf-disc and nnrf-nfm answer 204.
func protected(t *testing.T) *nrf {
	n := start(t)
	own, err := OwnProfile(issuer, []profile.PLMN{{MCC: "001", MNC: "01"}}, limits)
	if err != nil {
		t.Fatal(err)
	}
	n.Own, n.APIRoot = own, "https://nrf.example"
	ok := func(name string) sbi.API {
		return n.Protect(sbi.API{Name: name, Version: "v1", Routes: []sbi.Route{{Method: "GET", Path: "/x", Handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }}}})
	}
	n.Handler = sbi.NewRouter(n.API(), ok("nnrf-nfm"), ok("nnrf-disc"))
	n.put(t, 1, "AMF", "")
	n.put(t, 2, "UDM", services(service("nudm-sdm", "")))
	return n
}

func (n *nrf) ask(api string, peer *sbi.Peer, authorization ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/"+api+"/v1/x", nil)
	for _, a := range authorization {
		r.Header.Add("Authorization", a)
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, sbi.WithPeer(r, peer))
	return w
}

// TS 29.500 §6.7.3.
func TestProtect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := protected(t)
		defer n.store.Close()
		get := func(change ...string) string { return "Bearer " + read(t, n.send(form(change...))).AccessToken }
		both := get("targetNfType", "NRF", "scope", "nnrf-disc nnrf-nfm")
		disc := get("targetNfType", "NRF", "scope", "nnrf-disc")
		one := get("targetNfType", "", "targetNfInstanceId", issuer, "scope", "nnrf-disc")
		udm := get()
		otherKey, err := newKey(newPrivate(t))
		if err != nil {
			t.Fatal(err)
		}
		forged, err := otherKey.Sign(map[string]any{"iss": issuer, "sub": number(1), "aud": "NRF", "scope": "nnrf-disc", "exp": time.Now().Unix() + 100})
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(disc, ".")
		other := strings.Split(both, ".")
		const invalid = `Bearer realm="https://nrf.example/nnrf-disc/v1", error="invalid_token"`
		check := func(name string, w *httptest.ResponseRecorder, status int, challenge string) {
			t.Helper()
			if w.Code != status || w.Header().Get("WWW-Authenticate") != challenge {
				t.Errorf("%s: %d %s", name, w.Code, w.Header())
			}
		}
		check("no token", n.ask("nnrf-disc", nil), 204, "")
		check("good", n.ask("nnrf-disc", nil, disc), 204, "")
		check("for both", n.ask("nnrf-nfm", nil, both), 204, "")
		check("for this NRF", n.ask("nnrf-disc", nil, one), 204, "")
		check("scheme in small letters", n.ask("nnrf-disc", nil, strings.Replace(disc, "Bearer", "bearer", 1)), 204, "")
		check("of the same NF", n.ask("nnrf-disc", &sbi.Peer{IDs: []string{number(1)}}, disc), 204, "")
		check("of another NF", n.ask("nnrf-disc", &sbi.Peer{IDs: []string{number(2)}}, disc), 401, invalid)
		check("other scope", n.ask("nnrf-nfm", nil, disc), 403, `Bearer realm="https://nrf.example/nnrf-nfm/v1", error="insufficient_scope", scope="nnrf-nfm"`)
		for name, a := range map[string][]string{
			"for a UDM": {udm}, "other key": {"Bearer " + forged}, "two": {disc, disc}, "empty": {"Bearer"}, "other scheme": {"Basic eDp5"},
			"claims changed":   {parts[0] + "." + other[1] + "." + parts[2]},
			"no signature":     {parts[0] + "." + parts[1] + "."},
			"cut":              {parts[0] + "." + parts[1]},
			"alg none":         {"Bearer eyJhbGciOiJub25lIn0." + parts[1] + "."},
			"rest behind it":   {disc + ".x"},
			"signature padded": {disc + "="},
		} {
			check(name, n.ask("nnrf-disc", nil, a...), 401, invalid)
		}
		if strings.Contains(n.log.String(), parts[2]) {
			t.Error("a token is in the log")
		}
		time.Sleep(15*time.Minute - time.Second)
		check("last second", n.ask("nnrf-disc", nil, disc), 204, "")
		time.Sleep(time.Second)
		check("expired", n.ask("nnrf-disc", nil, disc), 401, invalid)
		n.Key = nil
		check("no key", n.ask("nnrf-disc", nil, disc), 401, invalid)
		check("no key and no token", n.ask("nnrf-disc", nil), 204, "")
	})
}

func FuzzVerify(f *testing.F) {
	k, err := newKey(newPrivate(f))
	if err != nil {
		f.Fatal(err)
	}
	s, err := k.Sign(map[string]any{"sub": "x"})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(s)
	f.Add(k.header + "..")
	f.Fuzz(func(t *testing.T, x string) {
		if _, ok := k.verify(x); ok && x != s {
			t.Error("not ours:", x)
		}
	})
}
