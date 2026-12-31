package sbi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"vectorcore-nrf/internal/keyfile"
)

// TLSFiles says how to use TLS (TS 33.501 §13.1).
type TLSFiles struct {
	Cert, Key, CA string // PEM files; Cert is ours, with the intermediate ones
	ClientCerts   bool   // the NFs must have a certificate too
	Need          Need   // what it must tell of them
}

// Need is what a client certificate must have. By TS 33.310 §6.1.3c.3 it "should"
// have the NF instance ID and "shall" have the NF type. What it has must always
// match.
type Need int

// Open5GS makes a new instance ID at every start (ogs_sbi_context_init,
// lib/sbi/context.c, 157f611): its certificates can have the type only.
const (
	NeedNothing Need = iota
	NeedType
	NeedInstance // and the type
)

// TLS is what LoadTLS read.
type TLS struct {
	server   *tls.Config
	files    TLSFiles
	Client   *tls.Config // for requests of ours
	Leaf     *x509.Certificate
	Verified bool // the NFs show who they are
}

// The profile of TS 33.210 §6.2.3 for TLS 1.2: AEAD and ephemeral keys only. The
// suites with DHE it also names are not in Go. Those of TLS 1.3 are fixed.
var suites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
}

// LoadTLS reads the files. The key must not be readable by others.
func LoadTLS(f TLSFiles) (*TLS, error) {
	key, err := keyfile.Read(f.Key)
	if err != nil {
		return nil, fmt.Errorf("key_file: %w", err)
	}
	chain, err := os.ReadFile(f.Cert)
	if err != nil {
		return nil, fmt.Errorf("cert_file: %w", err)
	}
	cert, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, fmt.Errorf("cert_file and key_file: %w", err)
	}
	if now := time.Now(); now.Before(cert.Leaf.NotBefore) || now.After(cert.Leaf.NotAfter) {
		return nil, fmt.Errorf("cert_file: only valid from %s to %s", cert.Leaf.NotBefore, cert.Leaf.NotAfter)
	}
	ca, err := os.ReadFile(f.CA)
	if err != nil {
		return nil, fmt.Errorf("ca_file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(bytes.TrimSpace(ca)) {
		return nil, errors.New("ca_file: there is no certificate in PEM")
	}
	base := &tls.Config{MinVersion: tls.VersionTLS12, CipherSuites: suites, Certificates: []tls.Certificate{cert}}
	t := &TLS{server: base, files: f, Client: base.Clone(), Leaf: cert.Leaf, Verified: f.ClientCerts}
	t.Client.RootCAs = pool
	if f.ClientCerts {
		t.server.ClientAuth, t.server.ClientCAs = tls.RequireAndVerifyClientCert, pool
	}
	return t, nil
}

// Peer is who sent a request, by the certificate. A nil *Peer is one that did not
// have to show it: then an NF is only who it claims to be.
type Peer struct {
	IDs   []string // NF instance IDs, in lower case
	Types []string // NF types
	// Name is for the log.
	Name string

	need Need
}

type peerKey struct{}

// PeerOf returns the sender of a request.
func PeerOf(r *http.Request) *Peer {
	p, _ := r.Context().Value(peerKey{}).(*Peer)
	return p
}

// WithPeer returns the request with its sender.
func WithPeer(r *http.Request, p *Peer) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), peerKey{}, p))
}

// nfTypes is the certificate extension id-pe-nftypes (RFC 9310 §3).
var nfTypes = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 34}

// newPeer reads the identity from a certificate that was verified (TS 33.310
// §6.1.3c.3): "a URI-ID with the URI for the NF Instance ID as an URN", and the
// NF types. An NF that is several at once can have more of them.
func newPeer(c *x509.Certificate, need Need) *Peer {
	p := &Peer{need: need, Name: c.Subject.String()}
	for _, u := range c.URIs {
		if id, ok := strings.CutPrefix(strings.ToLower(u.String()), "urn:uuid:"); ok {
			p.IDs = append(p.IDs, id)
		}
	}
	for _, e := range c.Extensions {
		if e.Id.Equal(nfTypes) {
			if rest, err := asn1.Unmarshal(e.Value, &p.Types); err != nil || len(rest) > 0 || len(p.Types) == 0 {
				p.Types = []string{""} // no type
			}
		}
	}
	return p
}

// Refuses tells why the sender may not act as an NF with this ID and type, or "".
// An empty one is not checked: the request does not tell it.
//
// An SCP forwards the requests of other NFs, and may speak for all: their
// authentication is "implicit, i.e. by relying on authentication between NF
// Service Consumer and SCP, and between SCP and NRF" (TS 33.501 §13.3.1.2).
func (p *Peer) Refuses(id, nfType string) string {
	if p == nil || slices.Contains(p.Types, "SCP") {
		return ""
	}
	check := func(what, claimed string, has []string, need bool) string {
		switch {
		case claimed == "" || slices.Contains(has, claimed):
			return ""
		case has == nil && need:
			return "the certificate of the sender has no " + what
		case has == nil:
			return ""
		}
		return "the certificate of the sender has another " + what
	}
	if why := check("NF instance ID", strings.ToLower(id), p.IDs, p.need >= NeedInstance); why != "" {
		return why
	}
	return check("NF type", nfType, p.Types, p.need >= NeedType)
}

// Check is Refuses as an answer. The text has no cause for it (TS 29.500 table
// 5.2.7.2-1).
func (p *Peer) Check(id, nfType string) error {
	if why := p.Refuses(id, nfType); why != "" {
		return &Problem{Status: http.StatusForbidden, Detail: why}
	}
	return nil
}

// identify adds the Peer to every request, if the NFs have to show who they are.
func (t *TLS) identify(next http.Handler) http.Handler {
	if !t.Verified {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			WriteProblem(w, Problem{Status: http.StatusForbidden, Detail: "a client certificate is required"})
			return
		}
		p := newPeer(r.TLS.PeerCertificates[0], t.files.Need)
		next.ServeHTTP(w, WithPeer(r, p))
	})
}
