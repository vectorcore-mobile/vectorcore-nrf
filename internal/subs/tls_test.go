package subs

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Notifications over TLS: HTTP/2, with our certificate, and only to a server of the
// right CA.
func TestNotifyTLS(t *testing.T) {
	var proto, certs int
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		proto, certs = r.ProtoMajor, len(r.TLS.PeerCertificates)
	}))
	s.EnableHTTP2, s.TLS = true, &tls.Config{ClientAuth: tls.RequestClientCert}
	s.StartTLS()
	defer s.Close()
	cfg := config(t)
	cfg.TLS = &tls.Config{RootCAs: x509.NewCertPool(), Certificates: s.TLS.Certificates}
	cfg.TLS.RootCAs.AddCert(s.Certificate())
	r, err := newClient(cfg).Post(s.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if proto != 2 || certs != 1 {
		t.Errorf("HTTP/%d, %d certificates", proto, certs)
	}
	cfg.TLS = nil // the CAs of the system
	if r, err := newClient(cfg).Post(s.URL, "application/json", nil); err == nil {
		r.Body.Close()
		t.Error("a server of an unknown CA was trusted")
	}
}
