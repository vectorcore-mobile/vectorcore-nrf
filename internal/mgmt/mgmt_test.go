package mgmt

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"vectorcore-nrf/internal/sbi"
)

func TestServer(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	sbiServer, err := sbi.Start("127.0.0.1:0", "", sbi.NewRouter(), sbi.Limits{MaxConnections: 1, MaxStreams: 1, MaxHeaderBytes: 8192,
		MaxBodyBytes: 1024, ReadTimeout: time.Second, WriteTimeout: time.Second, IdleTimeout: time.Second}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer sbiServer.Stop(context.Background())
	h := Handler(Source{Version: "1.2.3", BuildDate: "today", StartedAt: time.Now(), SBI: sbiServer})
	s, err := Start("127.0.0.1:0", h, Limits{time.Second, time.Second, time.Second}, log)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, string) {
		t.Helper()
		r, err := http.Get("http://" + s.Addr() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if code, body := get("/api/v1/health"); code != 200 || !strings.Contains(body, `"ok"`) {
		t.Error(code, body)
	}
	code, body := get("/api/v1/status")
	var st Status
	if err := json.Unmarshal([]byte(body), &st); err != nil || code != 200 || st.Version != "1.2.3" || st.SBI.Listen != sbiServer.Addr() {
		t.Error(code, body, err)
	}
	if code, body := get("/metrics"); code != 200 || !strings.Contains(body, "nrf_build_info{version=\"1.2.3\"} 1\n") {
		t.Error(code, body)
	}
	if code, _ := get("/api/v1/openapi.json"); code != 200 {
		t.Error("openapi:", code)
	}
	// The management port does not serve the 5GC APIs.
	if code, _ := get("/nnrf-nfm/v1/nf-instances"); code != 404 {
		t.Error("nnrf-nfm:", code)
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Error(err)
	}
}
