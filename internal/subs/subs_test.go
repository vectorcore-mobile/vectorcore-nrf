package subs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

const (
	id   = "4947a69a-f61b-4bc1-b9da-47c9c5d14b64"
	root = "http://nrf.example:7777"
)

var plmns = []profile.PLMN{{MCC: "001", MNC: "01"}}

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// subscriberNF is the other side: it answers the notifications.
type subscriberNF struct {
	mu     sync.Mutex
	got    []string // "uri event condition status-of-the-NF"
	bodies []map[string]any
	header http.Header
	answer func(uri, event string) int // 0: not reachable
}

func (n *subscriberNF) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	event, _ := m["event"].(string)
	status := 204
	n.mu.Lock()
	answer := n.answer
	n.mu.Unlock()
	if answer != nil {
		status = answer(r.URL.String(), event)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	line := strings.TrimPrefix(event, "NF_")
	if c, ok := m["conditionEvent"].(string); ok {
		line += " " + c
	}
	if p, ok := m["nfProfile"].(map[string]any); ok {
		line += " " + p["nfStatus"].(string)
	}
	if status != 204 {
		line += fmt.Sprintf(" ->%d", status)
	}
	n.got, n.bodies, n.header = append(n.got, line), append(n.bodies, m), r.Header
	if status == 0 {
		return nil, errors.New("not reachable")
	}
	return &http.Response{StatusCode: status, Body: http.NoBody, Request: r}, nil
}

func (n *subscriberNF) expect(t *testing.T, want ...string) {
	t.Helper()
	synctest.Wait()
	n.mu.Lock()
	defer n.mu.Unlock()
	if strings.Join(n.got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", n.got, want)
	}
	n.got = nil
}

func (n *subscriberNF) set(answer func(uri, event string) int) {
	n.mu.Lock()
	n.answer = answer
	n.mu.Unlock()
}

type nrf struct {
	*Manager
	store *store.Store
	nf    *subscriberNF
}

func config(t testing.TB) Config {
	return Config{APIRoot: root, PLMNs: plmns, Validity: time.Hour, MaxSubscriptions: 3, MaxBytes: 4096, MaxDepth: 16, LoadChange: 10,
		Grace: time.Minute, Timeout: 5 * time.Second, RetryMax: 8 * time.Second, PingInterval: time.Minute,
		StateFile: filepath.Join(t.TempDir(), "nrf.json"), Log: slog.New(slog.DiscardHandler)}
}

func start(t testing.TB, cfg Config) *nrf {
	t.Helper()
	n := &nrf{nf: &subscriberNF{}}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Transport: n.nf}
	}
	cfg.Find = func(id string) (*profile.Profile, bool) { i, ok := n.store.Get(id); return i.Profile, ok }
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	n.Manager = m
	n.store = store.New(store.Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 5 * time.Second, RemoveAfter: time.Minute, PLMNs: plmns,
		Profile: limits, MaxInstances: 1000, MaxBytes: 1 << 20, OnEvent: m.Event})
	return n
}

var limits = profile.Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

func (n *nrf) stop() {
	n.store.Close()
	n.Manager.Close()
}

func (n *nrf) put(t testing.TB, id, more string) {
	t.Helper()
	p, err := profile.Parse([]byte(`{"nfInstanceId":"`+id+`","nfType":"SMF","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]`+more+`}`), limits)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.store.Put(p, ""); err != nil {
		t.Fatal(err)
	}
}

func (n *nrf) patch(t testing.TB, id, ops string) {
	t.Helper()
	if _, _, err := n.store.Patch(id, "", []byte("["+ops+"]"), nil); err != nil {
		t.Fatal(err)
	}
}

const smfs = `"reqNfType":"AMF","requesterFeatures":"1","subscrCond":{"nfType":"SMF"}`

func (n *nrf) subscribe(t testing.TB, more string) string {
	t.Helper()
	id, _, err := n.Subscribe([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9:7777/notify",`+more+`}`), anyone)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func expectProblem(t *testing.T, err error, status int, cause string) {
	t.Helper()
	var p *sbi.Problem
	if !errors.As(err, &p) || p.Status != status || p.Cause != cause {
		t.Errorf("%v, want %d %s", err, status, cause)
	}
}

const heartbeat = `{"op":"replace","path":"/nfStatus","value":"REGISTERED"}`

// §5.2.2.6.2 and §6.1.6.2.17.
func TestNotifications(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		sub := n.subscribe(t, smfs)
		n.put(t, id, `,"allowedNfTypes":["AMF"]`)
		n.nf.expect(t, "REGISTERED REGISTERED")
		b, _ := json.Marshal(n.nf.bodies[0])
		if want := `{"event":"NF_REGISTERED","nfInstanceUri":"` + root + `/nnrf-nfm/v1/nf-instances/` + id + `","nfProfile":{"heartBeatTimer":10,"ipv4Addresses":["192.0.2.1"],"nfInstanceId":"` +
			id + `","nfStatus":"REGISTERED","nfType":"SMF","plmnList":[{"mcc":"001","mnc":"01"}]},"subscriptionContext":{"subscrCond":{"nfType":"SMF"},"subscriptionId":"` + sub + `"}}`; string(b) != want {
			t.Errorf("%s\n%s", b, want)
		}
		if h := n.nf.header; h.Get("3gpp-Sbi-Callback") != "Nnrf_NFManagement_NFStatusNotify" || h.Get("Content-Type") != "application/json" ||
			h.Get("User-Agent") != "NRF-"+n.InstanceID() {
			t.Errorf("%v", h)
		}

		n.patch(t, id, heartbeat) // changes nothing
		n.nf.expect(t)
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED")
		if m := n.nf.bodies[1]; m["profileChanges"] != nil || m["nfProfile"].(map[string]any)["priority"] != 1.0 { // NOTE 1
			t.Errorf("%v", m)
		}
		// The subscriber is not allowed any more, and then again: NOTE 3.
		n.patch(t, id, `{"op":"replace","path":"/allowedNfTypes","value":["PCF"]},{"op":"replace","path":"/ipv4Addresses/0","value":"192.0.2.77"}`)
		n.nf.expect(t, "PROFILE_CHANGED NF_REMOVED REGISTERED")
		if b, _ := json.Marshal(n.nf.bodies[2]); strings.Contains(string(b), "192.0.2.77") || strings.Contains(string(b), "allowed") {
			t.Errorf("it learned what it may not know: %s", b)
		}
		n.patch(t, id, `{"op":"replace","path":"/priority","value":2}`)
		n.nf.expect(t)
		n.patch(t, id, `{"op":"remove","path":"/allowedNfTypes"}`)
		n.nf.expect(t, "PROFILE_CHANGED NF_ADDED REGISTERED")

		// No heartbeats: SUSPENDED is a change of the profile, the removal is not.
		time.Sleep(15 * time.Second)
		n.nf.expect(t, "PROFILE_CHANGED SUSPENDED")
		time.Sleep(time.Minute)
		n.nf.expect(t, "DEREGISTERED")
		if m := n.nf.bodies[len(n.nf.bodies)-1]; m["nfProfile"] != nil {
			t.Errorf("%v", m)
		}

		n.put(t, number(1), "")
		n.nf.expect(t, "REGISTERED REGISTERED")
		if err := n.Unsubscribe(sub, anyone); err != nil {
			t.Error(err)
		}
		if err := n.store.Remove(number(1), ""); err != nil {
			t.Error(err)
		}
		n.nf.expect(t)
	})
}

// reqNotifEvents (§6.1.6.2.16).
func TestOnlyWantedEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.subscribe(t, smfs+`,"reqNotifEvents":["NF_DEREGISTERED"]`)
		n.put(t, id, "")
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t)
		_ = n.store.Remove(id, "")
		n.nf.expect(t, "DEREGISTERED")
	})
}

// §6.1.6.2.16 NOTE 3: small changes of a load are not told, but not forgotten.
func TestLoadThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.subscribe(t, smfs)
		n.put(t, id, `,"load":0`)
		n.nf.expect(t, "REGISTERED REGISTERED")
		for load := 3; load <= 9; load += 3 {
			n.patch(t, id, fmt.Sprintf(`%s,{"op":"replace","path":"/load","value":%d}`, heartbeat, load))
			n.nf.expect(t)
		}
		n.patch(t, id, heartbeat+`,{"op":"replace","path":"/load","value":10}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED")
		n.patch(t, id, heartbeat+`,{"op":"replace","path":"/load","value":11}`)
		n.nf.expect(t)
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED")
	})
}

// open5gs answers as ogs_nnrf_nfm_handle_nf_status_notify does (lib/sbi/
// nnrf-handler.c, 157f611): 400 to NF_PROFILE_CHANGED.
func open5gs(_, event string) int {
	if event == changed {
		return 400
	}
	return 204
}

// DEV-001 and DEV-002. If this fails because someone went back to the standard:
// read temp/DEVIATIONS.md first.
func TestOpen5GSFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		n := start(t, cfg)
		n.nf.set(open5gs)
		n.subscribe(t, smfs)
		n.put(t, id, "")
		n.nf.expect(t, "REGISTERED REGISTERED")
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->400", "REGISTERED REGISTERED") // the standard first
		if m := n.nf.bodies[2]; m["nfProfile"].(map[string]any)["priority"] != 1.0 || m["conditionEvent"] != nil {
			t.Errorf("%v", m)
		}
		n.patch(t, id, `{"op":"replace","path":"/priority","value":2}`)
		n.nf.expect(t, "REGISTERED REGISTERED") // it has learned
		time.Sleep(15 * time.Second)
		n.nf.expect(t, "DEREGISTERED") // SUSPENDED
		n.patch(t, id, heartbeat)
		n.nf.expect(t, "REGISTERED REGISTERED")
		n.patch(t, id, `{"op":"replace","path":"/nfStatus","value":"UNDISCOVERABLE"}`)
		n.nf.expect(t, "DEREGISTERED")
		_ = n.store.Remove(id, "")
		n.nf.expect(t) // it knows already

		// Also if the suspension is the first thing it refuses.
		n.subscribe(t, smfs)
		n.put(t, id, "")
		n.nf.expect(t, "REGISTERED REGISTERED", "REGISTERED REGISTERED")
		time.Sleep(15 * time.Second)
		synctest.Wait()
		n.nf.mu.Lock()
		got := strings.Join(n.nf.got, "|")
		n.nf.mu.Unlock()
		if strings.Count(got, "DEREGISTERED") != 2 || strings.Count(got, "->400") != 1 {
			t.Error(got)
		}
		n.stop()

		// It is remembered over a restart.
		n = start(t, cfg)
		defer n.stop()
		n.nf.set(open5gs)
		n.put(t, id, `,"priority":3`)
		n.nf.expect(t, "REGISTERED REGISTERED", "REGISTERED REGISTERED")
	})
}

// DEV-003: an Open5GS NF that starts while another is SUSPENDED does not find it
// in the list. It must learn of it when the heartbeats return.
func TestOpen5GSRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.nf.set(open5gs)
		n.put(t, id, "")
		time.Sleep(15 * time.Second)
		synctest.Wait()
		n.subscribe(t, smfs)
		n.nf.expect(t)
		n.patch(t, id, heartbeat)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->400", "REGISTERED REGISTERED")
		if n.nf.bodies[1]["nfProfile"] == nil {
			t.Error("without the profile")
		}
	})
}

// A subscriber that knows the event but has another reason for 400 does not
// lose the standard.
func TestOther400(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.subscribe(t, smfs)
		n.put(t, id, "")
		n.nf.expect(t, "REGISTERED REGISTERED")
		n.nf.set(func(string, string) int { return 400 })
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->400", "REGISTERED REGISTERED ->400")
		n.nf.set(nil)
		n.patch(t, id, `{"op":"replace","path":"/priority","value":2}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED")
	})
}

// A dead subscriber is told the final state when it is back, and the others do
// not wait for it.
func TestDeadSubscriber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.subscribe(t, smfs)
		n.put(t, id, "")
		n.nf.expect(t, "REGISTERED REGISTERED")
		n.nf.set(func(string, string) int { return 0 })
		n.patch(t, id, `{"op":"add","path":"/priority","value":1}`)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->0")
		n.put(t, number(1), "")           // stays
		n.put(t, number(2), "")           // comes
		_ = n.store.Remove(number(2), "") // and goes
		n.patch(t, id, `{"op":"replace","path":"/priority","value":2}`)
		n.nf.expect(t)
		for _, after := range []int{1, 2, 4, 8} { // no more often
			n.patch(t, id, heartbeat)
			n.patch(t, number(1), heartbeat)
			time.Sleep(time.Duration(after)*time.Second - 1)
			n.nf.expect(t)
			time.Sleep(1)
			n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->0")
		}
		n.nf.set(func(string, string) int { return 503 })
		n.patch(t, id, heartbeat)
		n.patch(t, number(1), heartbeat)
		time.Sleep(8 * time.Second)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED ->503")
		n.nf.set(nil)
		n.patch(t, id, heartbeat)
		n.patch(t, number(1), heartbeat)
		time.Sleep(8 * time.Second)
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED", "REGISTERED REGISTERED")
		if p := n.nf.bodies[len(n.nf.bodies)-2]["nfProfile"].(map[string]any); p["priority"] != 2.0 {
			t.Errorf("%v", p)
		}
	})
}

func TestSlowSubscriberHoldsUpNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.nf.set(func(uri, _ string) int {
			if strings.HasSuffix(uri, "slow") {
				time.Sleep(4 * time.Second)
			}
			return 204
		})
		if _, _, err := n.Subscribe([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/slow",`+smfs+`}`), anyone); err != nil {
			t.Fatal(err)
		}
		n.subscribe(t, smfs)
		for i := range 5 {
			n.put(t, number(i), "")
		}
		n.nf.expect(t, strings.Split(strings.Repeat("REGISTERED REGISTERED|", 5), "|")[:5]...)
	})
}

// §5.2.2.5.2, §5.2.2.5.6, §5.2.2.7.
func TestValidity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
		patch := func(v string) []byte {
			return []byte(`[{"op":"replace","path":"/validityTime","value":"` + v + `"}]`)
		}
		for asked, want := range map[string]string{"": at(time.Hour), at(time.Minute): at(time.Minute), at(2 * time.Hour): at(time.Hour), at(-time.Hour): at(time.Hour)} {
			more := smfs
			if asked != "" {
				more += `,"validityTime":"` + asked + `"`
			}
			sub, answer, err := n.Subscribe([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/",`+more+`}`), anyone)
			if err != nil {
				t.Fatal(err)
			}
			var got struct{ ValidityTime, SubscriptionID, NRFSupportedFeatures string }
			_ = json.Unmarshal(answer, &got)
			if got.ValidityTime != want || got.SubscriptionID != sub || strings.Contains(sub, "-") || got.NRFSupportedFeatures != "5" {
				t.Errorf("asked %q: %s", asked, answer)
			}
			_ = n.Unsubscribe(sub, anyone)
		}

		sub := n.subscribe(t, smfs)
		time.Sleep(30 * time.Minute)
		if answer, err := n.Extend(sub, patch(at(time.Hour)), anyone); err != nil || answer != nil {
			t.Errorf("%s, %v", answer, err)
		}
		answer, err := n.Extend(sub, patch(at(3*time.Hour)), anyone)
		if err != nil || !strings.Contains(string(answer), `"validityTime":"`+at(time.Hour)+`"`) || !strings.Contains(string(answer), "nfStatusNotificationUri") {
			t.Errorf("%s, %v", answer, err)
		}
		_, err = n.Extend(sub, []byte(`[{"op":"replace","path":"/reqNfType","value":"PCF"}]`), anyone)
		expectProblem(t, err, 403, "MODIFICATION_NOT_ALLOWED")
		_, err = n.Extend(sub, patch("soon"), anyone)
		expectProblem(t, err, 400, "MANDATORY_IE_INCORRECT")
		_, err = n.Extend(sub, []byte(`{}`), anyone)
		expectProblem(t, err, 400, "INVALID_MSG_FORMAT")
		time.Sleep(time.Hour - 1)
		synctest.Wait()
		if n.Count() != 1 {
			t.Error("expired too early")
		}
		time.Sleep(1)
		synctest.Wait()
		if n.Count() != 0 {
			t.Error("not expired")
		}
		_, err = n.Extend(sub, patch(at(time.Hour)), anyone)
		expectProblem(t, err, 404, "SUBSCRIPTION_NOT_FOUND")
		expectProblem(t, n.Unsubscribe(sub, anyone), 404, "SUBSCRIPTION_NOT_FOUND")
	})
}

func TestSubscribeRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		n := start(t, cfg)
		defer func() { n.stop() }()
		try := func(more string) error {
			_, _, err := n.Subscribe([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/","reqNfType":"AMF"`+more+`}`), anyone)
			return err
		}
		expectProblem(t, try(""), 403, "SUBSCRIPTION_NOT_ALLOWED")
		one := `,"subscrCond":{"nfInstanceId":"` + id + `"}`
		expectProblem(t, try(one), 404, "NF_NOT_FOUND") // §6.1.7.3
		n.put(t, id, `,"allowedNfTypes":["PCF"]`)
		expectProblem(t, try(one), 403, "SUBSCRIPTION_NOT_ALLOWED")
		n.put(t, id, "")
		if err := try(one); err != nil {
			t.Error(err)
		}
		expectProblem(t, try(`,"subscrCond":{"nfType":"SMF"},"x":"`+strings.Repeat("x", 4096)+`"`), 413, "")
		// max_bytes: one over it, and exactly at it.
		fixed := len(`{"nfStatusNotificationUri":"http://192.0.2.9/","reqNfType":"AMF"` + one + `,"x":""}`)
		sized := func(n int) error { return try(one + `,"x":"` + strings.Repeat("x", n-fixed) + `"`) }
		expectProblem(t, sized(cfg.MaxBytes+1), 413, "")
		if err := errors.Join(try(one), sized(cfg.MaxBytes)); err != nil {
			t.Error(err)
		}
		expectProblem(t, try(one), 500, "INSUFFICIENT_RESOURCES")
		n.stop()

		cfg.AllowAll, cfg.MaxSubscriptions = true, 10
		n = start(t, cfg)
		if err := try(""); err != nil {
			t.Error(err)
		}
	})
}

// The state file: subscriptions stay, and the subscribers are told only what is
// new after the restart.
func TestRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(t)
		n := start(t, cfg)
		sub := n.subscribe(t, smfs)
		n.put(t, number(1), "")
		n.put(t, number(2), "")
		n.put(t, number(3), "")
		n.nf.expect(t, "REGISTERED REGISTERED", "REGISTERED REGISTERED", "REGISTERED REGISTERED")
		me := n.InstanceID()
		time.Sleep(time.Second)
		n.stop()
		if i, err := os.Stat(cfg.StateFile); err != nil || i.Mode().Perm() != 0o600 {
			t.Error(i.Mode(), err)
		}

		time.Sleep(10 * time.Minute)
		n = start(t, cfg)
		defer func() { n.stop() }()
		if n.InstanceID() != me || n.Count() != 1 {
			t.Error("ID or subscription lost:", n.InstanceID(), n.Count())
		}
		time.Sleep(5 * time.Second)
		n.put(t, number(1), "")              // as it was
		n.put(t, number(2), `,"priority":1`) // changed
		n.put(t, number(4), "")              // new
		n.nf.expect(t, "PROFILE_CHANGED REGISTERED", "REGISTERED REGISTERED")
		for range 13 { // number 3 has 60 s and its interval of 10 s
			n.nf.expect(t)
			time.Sleep(5*time.Second - 1)
			for _, i := range []int{1, 2, 4} {
				n.patch(t, number(i), heartbeat)
			}
		}
		n.nf.expect(t)
		time.Sleep(time.Second)
		n.nf.expect(t, "DEREGISTERED")
		if uri := n.nf.bodies[len(n.nf.bodies)-1]["nfInstanceUri"].(string); !strings.HasSuffix(uri, number(3)) {
			t.Error(uri)
		}
		if err := n.Unsubscribe(sub, anyone); err != nil {
			t.Error(err)
		}

		// It expires on time also if the NRF was off then.
		sub = n.subscribe(t, smfs)
		n.stop()
		time.Sleep(time.Hour)
		n = start(t, cfg)
		if n.Count() != 0 {
			t.Error("an old subscription came back")
		}
	})
}

func TestStateFile(t *testing.T) {
	cfg := config(t)
	cfg.Find = func(string) (*profile.Profile, bool) { return nil, false }
	for name, content := range map[string]string{"cut off": `{"version":1,"subscr`, "empty": "", "of a later version": `{"version":2}`} {
		if err := os.WriteFile(cfg.StateFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		n, err := New(cfg)
		if err != nil {
			t.Fatal(name, err)
		}
		if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "in use") {
			t.Error("two NRFs with one file:", err)
		}
		n.Close()
		aside, _ := filepath.Glob(cfg.StateFile + ".damaged-*")
		if len(aside) != 1 {
			t.Fatal(name, aside)
		}
		if b, _ := os.ReadFile(aside[0]); string(b) != content {
			t.Errorf("%s: kept %q", name, b)
		}
		_ = os.Remove(aside[0])
	}
	// One bad entry does not take the others with it.
	good := `{"id":"a","expires":"2999-01-01T00:00:00Z","data":{"nfStatusNotificationUri":"http://192.0.2.9/"}}`
	bad := `{"id":"b","expires":"2999-01-01T00:00:00Z","data":{}}`
	if err := os.WriteFile(cfg.StateFile, []byte(`{"version":1,"subscriptions":[`+bad+`,`+good+`],"nfs":[{}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := New(cfg)
	if err != nil || n.Count() != 1 {
		t.Fatal(err)
	}
	n.Close()

	cfg.InstanceID = id
	if n, err = New(cfg); err != nil || n.InstanceID() != id {
		t.Error("the ID of the config does not count:", err)
	}
	n.Close()
	cfg.StateFile = filepath.Join(t.TempDir(), "none", "nrf.json")
	if _, err := New(cfg); err == nil {
		t.Error("started without a place for the state file")
	}
}

// The real client: HTTP/2 with prior knowledge, no redirects, a time limit.
func TestClient(t *testing.T) {
	type request struct{ proto, path, body string }
	got := make(chan request, 10)
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- request{r.Proto, r.URL.Path, string(b)}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
		case "/slow":
			<-release
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	srv := httptest.NewUnstartedServer(h)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	defer close(release)

	cfg := config(t)
	cfg.Timeout = 300 * time.Millisecond
	cfg.Client = newClient(cfg)
	n := start(t, cfg)
	defer n.stop()
	send := func(path string) int {
		d, err := profile.ParseSubscription([]byte(`{"nfStatusNotificationUri":"`+srv.URL+path+`"}`), 16, plmns)
		if err != nil {
			t.Fatal(err)
		}
		n.mu.Lock()
		s := n.add(path, d, time.Now().Add(time.Hour))
		n.mu.Unlock()
		return s.send(&notification{event: deregistered, id: id})
	}
	if s := send("/ok"); s != 204 {
		t.Error(s)
	}
	if r := <-got; r.proto != "HTTP/2.0" || !strings.Contains(r.body, `"event":"NF_DEREGISTERED"`) {
		t.Errorf("%+v", r)
	}
	if s := send("/redirect"); s != 307 {
		t.Error(s)
	}
	<-got
	if s := send("/slow"); s != again {
		t.Error(s)
	}
	<-got
	if len(got) != 0 {
		t.Errorf("a redirect was followed: %+v", <-got)
	}
}

// A change that comes while an older one of the same NF is on its way.
func TestChangeDuringSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		n.subscribe(t, smfs)
		n.nf.set(func(string, string) int { time.Sleep(2 * time.Second); return 0 })
		n.put(t, id, "")
		synctest.Wait()
		n.patch(t, id, `{"op":"add","path":"/priority","value":7}`)
		n.nf.set(nil)
		time.Sleep(3 * time.Second)
		n.nf.expect(t, "REGISTERED REGISTERED ->0", "REGISTERED REGISTERED") // one, with all in it
		if p := n.nf.bodies[1]["nfProfile"].(map[string]any); p["priority"] != 7.0 {
			t.Errorf("%v", p)
		}
	})
}

// The timer of a subscription can fire while it is being extended.
func TestExtendedJustInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		sub := n.subscribe(t, smfs)
		n.mu.Lock()
		s := n.subs[sub]
		n.mu.Unlock()
		time.Sleep(time.Minute)
		n.expire(s)
		if n.Count() != 1 {
			t.Error("a subscription ended before its time")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if n.Count() != 0 {
			t.Error("not expired")
		}
	})
}

// Everything at once, for the race detector.
func TestConcurrent(t *testing.T) {
	cfg := config(t)
	cfg.MaxSubscriptions = 1000
	n := start(t, cfg)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 20 {
				sub := n.subscribe(t, smfs)
				n.put(t, number(i), fmt.Sprintf(`,"priority":%d`, j))
				_, _ = n.Extend(sub, []byte(`[{"op":"replace","path":"/validityTime","value":"2999-01-01T00:00:00Z"}]`), anyone)
				_ = n.store.Remove(number(i), "")
				if j%2 == 0 {
					_ = n.Unsubscribe(sub, anyone)
				}
			}
		})
	}
	wg.Wait()
	n.stop()
	if n.Count() != 80 {
		t.Error(n.Count())
	}
}

func anyone(string, string) error { return nil }

// Who may subscribe as an NF may also change and end the subscription, and nobody
// else.
func TestOnlyTheSubscriber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := start(t, config(t))
		defer n.stop()
		other := errors.New("other")
		var asked []string
		no := func(id, nfType string) error {
			asked = append(asked, id+" "+nfType)
			return other
		}
		body := []byte(`{"nfStatusNotificationUri":"http://192.0.2.9/","reqNfInstanceId":"` + number(1) + `",` + smfs + `}`)
		if _, _, err := n.Subscribe(body, no); err != other || n.Count() != 0 {
			t.Error(err)
		}
		id, _, err := n.Subscribe(body, anyone)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.Extend(id, []byte(`[{"op":"replace","path":"/validityTime","value":"2999-01-01T00:00:00Z"}]`), no); err != other {
			t.Error(err)
		}
		if err := n.Unsubscribe(id, no); err != other || n.Count() != 1 {
			t.Error(err)
		}
		if want := number(1) + " AMF"; len(asked) != 3 || asked[0] != want || asked[1] != want || asked[2] != want {
			t.Error(asked)
		}
	})
}
