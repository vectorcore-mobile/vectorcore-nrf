package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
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
	logFile := filepath.Join(dir, "log", "nrf.log")
	text := strings.NewReplacer("192.0.2.10:7777", freePort(t, 2), "127.0.0.1:8080", management,
		`file: ""`, "file: "+logFile, "/var/lib/vectorcore/nrf/nrf.json", filepath.Join(dir, "nrf.json")).Replace(string(b))
	path := filepath.Join(dir, "nrf.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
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
