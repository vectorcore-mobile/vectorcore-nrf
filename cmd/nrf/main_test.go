package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T, net127 int) string {
	t.Helper()
	// An address of this process and server alone, so that nobody takes the port
	// meanwhile.
	host := fmt.Sprintf("127.%d.%d.%d", net127, os.Getpid()>>8&255, os.Getpid()&255)
	l, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// The example config, on addresses of this machine and with a log file.
func TestRun(t *testing.T) {
	b, err := os.ReadFile("../../config/nrf.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir, management := t.TempDir(), freePort(t, 1)
	logFile, keyFile, sbi := filepath.Join(dir, "log", "nrf.log"), filepath.Join(dir, "token.key"), freePort(t, 2)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer("192.0.2.10:7777", sbi, "127.0.0.1:8080", management,
		`  file: ""`, "  file: "+logFile, "\n  key_file: \"\"", "\n  key_file: "+keyFile, "/var/lib/vectorcore/nrf/nrf.json", filepath.Join(dir, "nrf.json")).Replace(string(b))
	path := filepath.Join(dir, "nrf.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	short, cancel := context.WithTimeout(ctx, 5*time.Second) // it would run until then
	defer cancel()
	if err := run(short, path, false); err == nil || !strings.Contains(err.Error(), "access_tokens.key_file") {
		t.Fatal("started with a key that others can read:", err)
	}
	if err := os.Chmod(keyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	defer stop()
	done := make(chan error, 1)
	go func() { done <- run(ctx, path, false) }()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r, err := http.Get("http://" + management + "/api/v1/health")
		if err == nil {
			r.Body.Close()
			if r.StatusCode != http.StatusOK {
				t.Fatal(r.Status)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatal("stopped:", err)
		default:
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	r, err := (&http.Client{Transport: &http.Transport{Protocols: &p}}).PostForm("http://"+sbi+"/oauth2/token", url.Values{"grant_type": {"client_credentials"},
		"nfInstanceId": {"4947a69a-f61b-4bc1-b9da-47c9c5d14b64"}, "targetNfInstanceId": {"4947a69a-f61b-4bc1-b9da-47c9c5d14b64"}, "scope": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(answer), `"invalid_client"`) {
		t.Errorf("access token request: %s", answer)
	}
	if err := run(ctx, path, false); err == nil {
		t.Error("a second one started on the same address")
	}
	stop()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(logFile); !strings.Contains(string(b), "nrf started") {
		t.Errorf("log file: %q", b)
	}
}
