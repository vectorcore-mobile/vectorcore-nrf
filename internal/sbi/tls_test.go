package sbi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const amfID, smfID = "f81d4fae-7dec-41d0-a765-00a0c91e6bf6", "c84792af-f99f-4eca-a17c-ed0c9699e225"

// The example of RFC 9310 Appendix B. Its ID is not a UUID version 4.
const rfc9310 = `-----BEGIN CERTIFICATE-----
MIIC0DCCAlagAwIBAgIUDD5o44zEdfSghT2hMK+P/EjGHlowCgYIKoZIzj0EAwMw
FTETMBEGA1UECgwKRXhhbXBsZSBDQTAeFw0yMjExMjkxODE0NThaFw0yMzExMjkx
ODE0NThaMDkxCzAJBgNVBAYTAlVTMSowKAYDVQQKEyE1Z2MubW5jNDAwLm1jYzMx
MS4zZ3BwbmV0d29yay5vcmcwdjAQBgcqhkjOPQIBBgUrgQQAIgNiAATJ6IFHI683
q/JJjsJUfEiRFqGQ6uKDGJ0oqDP6wEhRAuvyEyz5pgRmz/7Mze1+s1qcnPU9mo1v
rIW9rjKhb/Hm8H9TPvnMQwCRCtKvCD90MkWvc/G8qyCBpCms3zNOJOijggFBMIIB
PTATBggrBgEFBQcBIgQHMAUWA0FNRjAXBgNVHSAEEDAOMAwGCmCGSAFlAwIBMDAw
DgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUFBwMCMB0GA1UdDgQWBBRM
Z5KgwYlYn885mKID55ZcEznIBzAfBgNVHSMEGDAWgBSIf6IE6QtqjXR2+p/xCtRh
4PqzNTAxBgNVHR8EKjAoMCagJKAihiBodHRwOi8vZXhhbXBsZS5jb20vZXhhbXBs
ZWNhLmNybDB1BgNVHREBAf8EazBpgjhhbWYxLmNsdXN0ZXIxLm5ldDIuYW1mLjVn
Yy5tbmM0MDAubWNjMzExLjNncHBuZXR3b3JrLm9yZ4YtdXJuOnV1aWQ6ZjgxZDRm
YWUtN2RlYy0xMWQwLWE3NjUtMDBhMGM5MWU2YmY2MAoGCCqGSM49BAMDA2gAMGUC
MEtQEut9kelkiMIMR+QzkSNGIuR30Lr23ftarLi9wMp3ZRIJYQgaAWc6gmf3MVAp
7QIxAKMoYAtw5srkNjE+Zg6CqEkf9f2banFltRuPbTp4B0Xraz5z/jn3NDPM9ata
SHUxOQ==
-----END CERTIFICATE-----`

func TestPeerOfTheRFC(t *testing.T) {
	b, _ := pem.Decode([]byte(rfc9310))
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	p := newPeer(c, NeedInstance)
	if !reflect.DeepEqual(p.IDs, []string{"f81d4fae-7dec-11d0-a765-00a0c91e6bf6"}) || !reflect.DeepEqual(p.Types, []string{"AMF"}) {
		t.Errorf("%+v", p)
	}
}

func TestRefuses(t *testing.T) {
	ids, amf := []string{amfID}, []string{"AMF"}
	for _, tt := range []struct {
		name       string
		p          *Peer
		id, nfType string
		ok         bool
	}{
		{"no certificate asked for", nil, smfID, "SMF", true},
		{"the same", &Peer{IDs: ids, Types: amf, need: NeedInstance}, amfID, "AMF", true},
		{"capitals", &Peer{IDs: ids, Types: amf}, strings.ToUpper(amfID), "AMF", true},
		{"other ID", &Peer{IDs: ids, Types: amf}, smfID, "AMF", false},
		{"other type", &Peer{IDs: ids, Types: amf}, amfID, "SMF", false},
		{"not told", &Peer{IDs: ids, Types: amf, need: NeedInstance}, "", "", true},
		{"several NFs in one", &Peer{IDs: []string{smfID, amfID}, Types: []string{"AMF", "SMF"}, need: NeedInstance}, amfID, "AMF", true},
		{"no identity", &Peer{}, amfID, "AMF", true},
		{"no identity, strict", &Peer{need: NeedInstance}, amfID, "", false},
		{"no type, strict", &Peer{IDs: ids, need: NeedInstance}, amfID, "AMF", false},
		{"type is enough", &Peer{Types: amf, need: NeedType}, amfID, "AMF", true},
		{"type is needed", &Peer{IDs: ids, need: NeedType}, amfID, "AMF", false},
		{"type but no ID", &Peer{Types: amf}, amfID, "SMF", false},
		{"SCP for another", &Peer{IDs: ids, Types: []string{"SCP"}, need: NeedInstance}, smfID, "SMF", true},
		{"type cannot be read", &Peer{Types: []string{""}}, "", "AMF", false},
	} {
		if err := tt.p.Check(tt.id, tt.nfType); (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		} else if p, _ := errors.AsType[*Problem](err); err != nil && p.Status != 403 {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// ca signs certificates for the tests.
type ca struct {
	t    *testing.T
	dir  string
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	n    int64
}

func newCA(t *testing.T) *ca {
	c := &ca{t: t, dir: t.TempDir()}
	c.cert, c.key = c.sign(&x509.Certificate{IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}, "ca")
	return c
}

// sign makes name.crt and name.key.
func (c *ca) sign(x *x509.Certificate, name string) (*x509.Certificate, *ecdsa.PrivateKey) {
	c.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		c.t.Fatal(err)
	}
	c.n++
	x.SerialNumber, x.Subject = big.NewInt(c.n), pkix.Name{CommonName: name}
	if x.NotAfter.IsZero() {
		x.NotBefore, x.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	}
	parent, parentKey := c.cert, c.key
	if parent == nil {
		parent, parentKey = x, key
	}
	der, err := x509.CreateCertificate(rand.Reader, x, parent, &key.PublicKey, parentKey)
	if err != nil {
		c.t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		c.t.Fatal(err)
	}
	c.write(name+".crt", "CERTIFICATE", der)
	c.write(name+".key", "PRIVATE KEY", private)
	out, err := x509.ParseCertificate(der)
	if err != nil {
		c.t.Fatal(err)
	}
	return out, key
}

func (c *ca) write(file, typ string, der []byte) {
	if err := os.WriteFile(c.path(file), pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *ca) path(file string) string { return filepath.Join(c.dir, file) }

// nf is a certificate by TS 33.310 §6.1.3c.3.
func (c *ca) nf(name, id string, types ...string) tls.Certificate {
	c.t.Helper()
	x := &x509.Certificate{KeyUsage: x509.KeyUsageDigitalSignature, DNSNames: []string{name + ".example"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	if id != "" {
		x.URIs = []*url.URL{{Scheme: "urn", Opaque: "uuid:" + id}}
	}
	if types != nil {
		v := []asn1.RawValue{}
		for _, s := range types {
			v = append(v, asn1.RawValue{Tag: asn1.TagIA5String, Bytes: []byte(s)})
		}
		der, err := asn1.Marshal(v)
		if err != nil {
			c.t.Fatal(err)
		}
		x.ExtraExtensions = []pkix.Extension{{Id: nfTypes, Value: der}}
	}
	c.sign(x, name)
	pair, err := tls.LoadX509KeyPair(c.path(name+".crt"), c.path(name+".key"))
	if err != nil {
		c.t.Fatal(err)
	}
	return pair
}

func (c *ca) files(clients bool) TLSFiles {
	return TLSFiles{Cert: c.path("nrf.crt"), Key: c.path("nrf.key"), CA: c.path("ca.crt"), ClientCerts: clients, Need: NeedInstance}
}

func (c *ca) serve(clients bool, l Limits) *Server {
	c.t.Helper()
	x, err := LoadTLS(c.files(clients))
	if err != nil {
		c.t.Fatal(err)
	}
	s, err := Start("127.0.0.1:0", "NRF-test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := PeerOf(r); p != nil {
			w.Header().Set("Peer", strings.Join(append(p.IDs, p.Types...), " "))
		}
	}), l, x, quiet)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = s.http.Close() })
	return s
}

// client is an NF that trusts the CA.
func (c *ca) client(change func(*tls.Config), certs ...tls.Certificate) *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	x := &tls.Config{RootCAs: pool, Certificates: certs}
	if change != nil {
		change(x)
	}
	var p http.Protocols
	p.SetHTTP2(true)
	tr := &http.Transport{TLSClientConfig: x, Protocols: &p}
	c.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func get(h *http.Client, s *Server) (*http.Response, error) {
	r, err := h.Get("https://" + s.Addr() + "/")
	if err == nil {
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
	}
	return r, err
}

// TS 33.501 §13.1.0: "All network functions shall support mutually authenticated
// TLS".
func TestMutualTLS(t *testing.T) {
	c, stranger := newCA(t), newCA(t)
	c.nf("nrf", smfID, "NRF")
	s := c.serve(true, limits)
	amf := c.nf("amf", amfID, "AMF")
	r, err := get(c.client(nil, amf), s)
	if err != nil || r.ProtoMajor != 2 || r.Header.Get("Peer") != amfID+" AMF" {
		t.Fatal(r, err)
	}
	expired := &x509.Certificate{NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(-time.Hour)}
	c.sign(expired, "old")
	old, err := tls.LoadX509KeyPair(c.path("old.crt"), c.path("old.key"))
	if err != nil {
		t.Fatal(err)
	}
	c.sign(&x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, "server")
	server, err := tls.LoadX509KeyPair(c.path("server.crt"), c.path("server.key"))
	if err != nil {
		t.Fatal(err)
	}
	before := s.Counters.Requests.Load()
	for name, h := range map[string]*http.Client{
		"no certificate":    c.client(nil),
		"of another CA":     c.client(func(x *tls.Config) { x.GetClientCertificate = always(stranger.nf("amf", amfID, "AMF")) }),
		"expired":           c.client(func(x *tls.Config) { x.GetClientCertificate = always(old) }),
		"not for a client":  c.client(func(x *tls.Config) { x.GetClientCertificate = always(server) }),
		"does not trust us": stranger.client(nil, amf),
	} {
		if r, err := get(h, s); err == nil {
			t.Errorf("%s: %s", name, r.Status)
		}
	}
	if n := s.Counters.Requests.Load(); n != before {
		t.Error("requests were served:", n-before)
	}
	// What must not work without TLS: neither h2c nor HTTP/1.1.
	if r, err := h2c(t).Get("http://" + s.Addr() + "/"); err == nil {
		t.Error("without TLS:", r.Status)
	}
}

func always(c tls.Certificate) func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	return func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c, nil }
}

func TestServerTLSOnly(t *testing.T) {
	c := newCA(t)
	c.nf("nrf", smfID, "NRF")
	s := c.serve(false, limits)
	if r, err := get(c.client(nil), s); err != nil || r.Header.Get("Peer") != "" {
		t.Error(r, err)
	}
}

// TS 33.210 §6.2: TLS 1.2 and 1.3 "shall be supported", 1.1 "shall not", and "Only
// cipher suites with AEAD (e.g. GCM) and PFS".
func TestTLSProfile(t *testing.T) {
	c := newCA(t)
	c.nf("nrf", smfID, "NRF")
	s, amf := c.serve(true, limits), c.nf("amf", amfID, "AMF")
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	// The handshake only: HTTP/2 has rules of its own.
	try := func(version uint16, suites ...uint16) error {
		x, err := tls.Dial("tcp", s.Addr(), &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{amf}, NextProtos: []string{"h2"},
			MinVersion: version, MaxVersion: version, CipherSuites: suites})
		if err == nil {
			x.Close()
		}
		return err
	}
	for name, err := range map[string]error{"1.2": try(tls.VersionTLS12), "1.3": try(tls.VersionTLS13),
		"mandatory suite": try(tls.VersionTLS12, tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256)} {
		if err != nil {
			t.Error(name, err)
		}
	}
	for name, err := range map[string]error{"1.1": try(tls.VersionTLS11), "1.0": try(tls.VersionTLS10),
		"CBC": try(tls.VersionTLS12, tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA)} {
		if err == nil {
			t.Error(name, "works")
		}
	}
}

func TestLoadTLS(t *testing.T) {
	c := newCA(t)
	c.nf("nrf", smfID, "NRF")
	c.nf("other", smfID, "NRF")
	c.sign(&x509.Certificate{NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: time.Now().Add(-time.Hour)}, "old")
	c.write("empty.crt", "X", nil)
	for _, tt := range []struct {
		why    string
		change func(*TLSFiles)
	}{
		{"cert_file: ", func(f *TLSFiles) { f.Cert = "none" }},
		{"key_file: ", func(f *TLSFiles) { f.Key = "none" }},
		{"ca_file: ", func(f *TLSFiles) { f.CA = "none" }},
		{"ca_file: ", func(f *TLSFiles) { f.CA = c.path("empty.crt") }},
		{"cert_file and key_file: ", func(f *TLSFiles) { f.Key = c.path("other.key") }},
		{"cert_file: only valid from", func(f *TLSFiles) { f.Cert, f.Key = c.path("old.crt"), c.path("old.key") }},
		{"chmod 600", func(f *TLSFiles) {
			if err := os.Chmod(f.Key, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		f := c.files(true)
		tt.change(&f)
		if _, err := LoadTLS(f); err == nil || !strings.Contains(err.Error(), tt.why) || strings.Contains(err.Error(), "PRIVATE KEY-") {
			t.Errorf("%s: %v", tt.why, err)
		}
	}
}

// A peer that says nothing does not keep its place: before, in and after the
// handshake.
func TestSilentTLSPeers(t *testing.T) {
	t.Parallel()
	c := newCA(t)
	c.nf("nrf", smfID, "NRF")
	l := limits
	l.ReadTimeout = 300 * time.Millisecond
	s := c.serve(false, l)
	closed(t, dial(t, s))
	half := dial(t, s)
	if _, err := half.Write([]byte{22, 3, 1, 2, 0, 1, 0, 1, 252, 3, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	closed(t, half)
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	x, err := tls.Dial("tcp", s.Addr(), &tls.Config{RootCAs: pool, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	start := time.Now()
	_ = x.SetReadDeadline(time.Now().Add(15 * time.Second)) // Go gives the preface 10 s
	_, err = io.Copy(io.Discard, x)
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		t.Error("still open after", time.Since(start))
	}
	waitOpen(t, s, 0)
}

// Whatever a certificate has in it, only a list of names is a type.
func FuzzPeer(f *testing.F) {
	for _, s := range []string{"0\x05\x16\x03AMF", "0\x0a\x16\x03AMF\x16\x03SCP", "0\x00", "\x16\x03SCP", "0\x05\x16\x03AMFx"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p := newPeer(&x509.Certificate{Extensions: []pkix.Extension{{Id: nfTypes, Value: b}}}, NeedNothing)
		if len(p.Types) == 0 {
			t.Fatal("an extension that cannot be read counts as none")
		}
		if p.Refuses("", "SCP") == "" && !bytes.Contains(b, []byte("SCP")) {
			t.Fatal(p.Types)
		}
	})
}
