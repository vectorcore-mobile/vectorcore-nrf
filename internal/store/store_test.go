package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
)

const id = "4947a69a-f61b-4bc1-b9da-47c9c5d14b64"

func config() Config {
	return Config{Heartbeat: 10, MinHeartbeat: 5, MaxHeartbeat: 60, Margin: 5 * time.Second, RemoveAfter: time.Minute,
		PLMNs:   []profile.PLMN{{MCC: "001", MNC: "01"}},
		Profile: profile.Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}, MaxInstances: 3, MaxBytes: 1 << 20}
}

func nf(t testing.TB, id, more string) *profile.Profile {
	t.Helper()
	p, err := profile.Parse([]byte(`{"nfInstanceId":"`+id+`","nfType":"SMF","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.1"]`+more+`}`), config().Profile)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func number(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// recorder keeps the events as "kind old-status>new-status".
type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) add(e Event) {
	status := func(p *profile.Profile) string {
		if p == nil {
			return ""
		}
		return p.Status
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, fmt.Sprintf("%d %s>%s", e.Kind, status(e.Old), status(e.New)))
}

func (r *recorder) expect(t *testing.T, want ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.Join(r.events, ",") != strings.Join(want, ",") {
		t.Errorf("events %q, want %q", r.events, want)
	}
	r.events = nil
}

func (r *recorder) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}

func open(t *testing.T, cfg Config) (*Store, *recorder) {
	r := &recorder{}
	cfg.OnEvent = r.add
	s := New(cfg)
	t.Cleanup(s.Close)
	return s, r
}

func put(t testing.TB, s *Store, p *profile.Profile) (Instance, bool) {
	t.Helper()
	i, created, err := s.Put(p, "")
	if err != nil {
		t.Fatal(err)
	}
	return i, created
}

func expectStatus(t *testing.T, err error, status int, cause string) {
	t.Helper()
	var p *sbi.Problem
	if !errors.As(err, &p) || p.Status != status || p.Cause != cause {
		t.Errorf("%v, want %d %s", err, status, cause)
	}
}

const heartbeat = `[{"op":"replace","path":"/nfStatus","value":"REGISTERED"}]`

func TestRegisterReplaceRemove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := open(t, config())
		a, created := put(t, s, nf(t, id, ""))
		if !created || a.Profile.HeartBeatTimer != 10 || len(a.Profile.PLMNs) != 1 || a.Profile.PLMNs[0].MNC != "01" {
			t.Errorf("%v %s", created, a.Profile.JSON())
		}
		r.expect(t, "0 >REGISTERED")
		// The same again is no change; another one is.
		if b, created := put(t, s, nf(t, id, "")); created || b.ETag != a.ETag {
			t.Error("the same profile again:", created, b.ETag)
		}
		r.expect(t)
		if b, created := put(t, s, nf(t, id, `,"priority":1`)); created || b.ETag == a.ETag {
			t.Error("another profile:", created)
		}
		r.expect(t, "1 REGISTERED>REGISTERED")
		// Upper and lower case are the same UUID.
		if _, ok := s.Get(strings.ToUpper(id)); !ok {
			t.Error("not found in upper case")
		}
		if err := s.Remove(id, ""); err != nil {
			t.Error(err)
		}
		r.expect(t, "2 REGISTERED>")
		if _, ok := s.Get(id); ok || len(s.All()) != 0 || s.bytes != 0 {
			t.Error("still there")
		}
		expectStatus(t, s.Remove(id, ""), 404, "")
		_, _, err := s.Patch(id, "", []byte(heartbeat), nil)
		expectStatus(t, err, 404, "")
		time.Sleep(time.Hour) // of the fake clock: no timer is left
		r.expect(t)
	})
}

// §6.1.6.2.2, heartBeatTimer and plmnList.
func TestAdditions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, config())
		for proposed, want := range map[int]int{4: 10, 5: 5, 60: 60, 61: 10} {
			if i, _ := put(t, s, nf(t, id, fmt.Sprintf(`,"heartBeatTimer":%d`, proposed))); i.Profile.HeartBeatTimer != want {
				t.Errorf("proposed %d, got %d", proposed, i.Profile.HeartBeatTimer)
			}
		}
		i, _ := put(t, s, nf(t, id, `,"plmnList":[{"mcc":"999","mnc":"70"}]`))
		if len(i.Profile.PLMNs) != 1 || i.Profile.PLMNs[0].MCC != "999" {
			t.Errorf("%+v", i.Profile.PLMNs)
		}
	})
}

// §5.2.2.3.2, with an interval of 10 s, a margin of 5 s and removal after 60 s.
func TestHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := open(t, config())
		a, _ := put(t, s, nf(t, id, ""))
		r.expect(t, "0 >REGISTERED")
		for range 10 {
			time.Sleep(15*time.Second - 1)
			i, changed, err := s.Patch(id, "", []byte(heartbeat), nil)
			if err != nil || changed || i.ETag != a.ETag {
				t.Fatal("heartbeat:", changed, err)
			}
		}
		r.expect(t)

		time.Sleep(15*time.Second - 1)
		synctest.Wait()
		r.expect(t)
		time.Sleep(1)
		synctest.Wait()
		r.expect(t, "1 REGISTERED>SUSPENDED")
		i, _ := s.Get(id)
		if i.Profile.Status != "SUSPENDED" || !strings.Contains(string(i.Profile.JSON()), `"nfStatus":"SUSPENDED"`) || i.ETag == a.ETag {
			t.Errorf("%s", i.Profile.JSON())
		}

		// A heartbeat brings it back, with the profile it had.
		if i, changed, err := s.Patch(id, "", []byte(heartbeat), nil); err != nil || !changed || i.ETag != a.ETag {
			t.Error("after the suspension:", changed, err)
		}
		r.expect(t, "1 SUSPENDED>REGISTERED")

		// A PATCH that fails is no sign of life.
		time.Sleep(14 * time.Second)
		if _, _, err := s.Patch(id, "", []byte(`[{"op":"remove","path":"/x"}]`), nil); err == nil {
			t.Error("accepted")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		r.expect(t, "1 REGISTERED>SUSPENDED")
		time.Sleep(time.Minute - 1)
		synctest.Wait()
		r.expect(t)
		time.Sleep(1)
		synctest.Wait()
		r.expect(t, "3 SUSPENDED>")
		if len(s.All()) != 0 || s.bytes != 0 {
			t.Error("still there")
		}
		if _, created := put(t, s, nf(t, id, "")); !created {
			t.Error("cannot register again")
		}
	})
}

// An NF that suspended itself, or is undiscoverable, needs heartbeats too.
func TestOwnStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := open(t, config())
		for _, status := range []string{"SUSPENDED", "UNDISCOVERABLE"} {
			i, _, err := s.Put(nf(t, id, ""), "")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.Patch(id, i.ETag, []byte(`[{"op":"replace","path":"/nfStatus","value":"`+status+`"}]`), nil); err != nil {
				t.Fatal(err)
			}
			r.forget()
			time.Sleep(2 * time.Minute)
			synctest.Wait()
			if status == "SUSPENDED" {
				r.expect(t, "3 SUSPENDED>")
			} else {
				r.expect(t, "1 UNDISCOVERABLE>SUSPENDED", "3 SUSPENDED>")
			}
		}
	})
}

// §6.1.6.2.2, §6.1.6.2.3: loadTimeStamp.
func TestLoadTimeStamp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, config())
		const svc = `,"load":7,"nfServiceList":{"a":{"serviceInstanceId":"a","serviceName":"nsmf-pdusession","scheme":"http","nfServiceStatus":"REGISTERED",
			"load":1,"versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}}`
		first, _ := put(t, s, nf(t, id, svc))
		stamp := func(at time.Time) string { return `"loadTimeStamp":"` + at.UTC().Format(time.RFC3339) + `"` }
		start := time.Now()
		if n := strings.Count(string(first.Profile.JSON()), stamp(start)); n != 2 {
			t.Fatalf("%d times in %s", n, first.Profile.JSON())
		}
		time.Sleep(3 * time.Second)
		do := func(ops string) (string, bool) {
			i, changed, err := s.Patch(id, "", []byte(ops), nil)
			if err != nil {
				t.Fatal(err)
			}
			return string(i.Profile.JSON()), changed
		}
		if _, changed := do(`[{"op":"replace","path":"/load","value":7}]`); changed {
			t.Error("the same load changed the profile")
		}
		if _, created, _ := s.Put(nf(t, id, svc), ""); created {
			t.Error("created")
		}
		if i, _ := s.Get(id); i.ETag != first.ETag {
			t.Error("the same PUT changed the profile")
		}
		if b, changed := do(`[{"op":"replace","path":"/load","value":8}]`); !changed || !strings.Contains(b, stamp(start)) || !strings.Contains(b, stamp(time.Now())) {
			t.Error("another load:", b)
		}
		if b, _ := do(`[{"op":"replace","path":"/load","value":9},{"op":"replace","path":"/loadTimeStamp","value":"2026-01-02T03:04:05Z"}]`); !strings.Contains(b, "2026-01-02T03:04:05Z") {
			t.Error("the time of the NF is lost:", b)
		}
	})
}

// RFC 9110 §13.1.1, with the strong comparison of §8.8.3.2.
func TestIfMatch(t *testing.T) {
	s, _ := open(t, config())
	i, _ := put(t, s, nf(t, id, ""))
	for header, ok := range map[string]bool{"": true, "*": true, i.ETag: true, `"x", ` + i.ETag: true, `"x"`: false, "W/" + i.ETag: false, strings.Trim(i.ETag, `"`): false} {
		_, _, err := s.Patch(id, header, []byte(heartbeat), nil)
		if ok && err != nil {
			t.Errorf("%s: %v", header, err)
		}
		if !ok {
			expectStatus(t, err, 412, "")
		}
	}
	p := nf(t, id, `,"priority":1`)
	_, _, err := s.Put(p, `"x"`)
	expectStatus(t, err, 412, "")
	expectStatus(t, s.Remove(id, `"x"`), 412, "")
	if now, _ := s.Get(id); now.ETag != i.ETag {
		t.Error("a refused request changed the profile")
	}
	if i, _, err = s.Put(p, i.ETag); err != nil {
		t.Error(err)
	}
	if err := s.Remove(id, i.ETag); err != nil {
		t.Error(err)
	}
	_, _, err = s.Put(p, "*") // there is none to match
	expectStatus(t, err, 412, "")
}

func TestLimits(t *testing.T) {
	s, r := open(t, config())
	for n := range 3 {
		put(t, s, nf(t, number(n), ""))
	}
	_, _, err := s.Put(nf(t, number(3), ""), "")
	expectStatus(t, err, 500, "INSUFFICIENT_RESOURCES")
	if _, created := put(t, s, nf(t, number(0), `,"priority":1`)); created { // those we have can go on
		t.Error("created")
	}
	if err := s.Remove(number(1), ""); err != nil {
		t.Error(err)
	}
	put(t, s, nf(t, number(3), ""))

	cfg := config()
	cfg.MaxBytes = 2000
	s, r = open(t, cfg)
	a, _ := put(t, s, nf(t, id, ""))
	r.forget()
	big := func(n int) error {
		_, _, err := s.Patch(id, "", []byte(`[{"op":"add","path":"/x","value":"`+strings.Repeat("x", n)+`"}]`), nil)
		return err
	}
	room := cfg.MaxBytes - len(a.Profile.JSON()) - len(`,"x":""`)
	expectStatus(t, big(room+1), 500, "INSUFFICIENT_RESOURCES")
	r.expect(t)
	if i, _ := s.Get(id); i.ETag != a.ETag {
		t.Error("a refused patch changed the profile")
	}
	if err := big(room); err != nil || s.bytes != cfg.MaxBytes {
		t.Error("at the limit:", err, s.bytes)
	}
	if _, _, err := s.Patch(id, "", []byte(heartbeat), nil); err != nil {
		t.Error("a heartbeat in a full store:", err)
	}
}

// Many NFs and readers at once: no update is lost, events fit together, and the
// bytes are counted right.
func TestConcurrent(t *testing.T) {
	cfg := config()
	// ID to the profile of the last event, as text: a PUT with the same profile is no
	// event, but the store then has another, equal *Profile.
	var last sync.Map
	cfg.OnEvent = func(e Event) {
		p := e.Old
		if p == nil {
			p = e.New
		}
		if prev, ok := last.Load(p.ID); ok != (e.Old != nil) || ok && prev != string(e.Old.JSON()) {
			t.Errorf("event %d does not follow the one before", e.Kind)
		}
		if e.New == nil {
			last.Delete(p.ID)
		} else {
			last.Store(p.ID, string(e.New.JSON()))
		}
	}
	s := New(cfg)
	defer s.Close()
	put(t, s, nf(t, number(0), `,"list":[0]`))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if _, _, err := s.Patch(number(0), "", []byte(`[{"op":"add","path":"/list/-","value":1}]`), nil); err != nil {
					t.Error(err)
				}
				if _, _, err := s.Put(nf(t, number(1), ""), ""); err != nil {
					t.Error(err)
				}
				_ = s.Remove(number(1), "")
				s.All()
				s.Get(number(1))
			}
		})
	}
	wg.Wait()
	i, _ := s.Get(number(0))
	if n := strings.Count(string(i.Profile.JSON()), ",1"); n != 400 {
		t.Errorf("%d of 400 updates", n)
	}
	total := 0
	for _, i := range s.All() {
		total += len(i.Profile.JSON())
	}
	if s.bytes != total {
		t.Errorf("counted %d bytes, there are %d", s.bytes, total)
	}
}

// A timer can fire while a heartbeat has the lock. It must then do nothing.
func TestTimerAfterHeartbeat(t *testing.T) {
	s, r := open(t, config())
	a, _ := put(t, s, nf(t, id, ""))
	r.forget()
	s.due(s.find(id))
	r.expect(t)
	if i, ok := s.Get(id); !ok || i.ETag != a.ETag {
		t.Error("suspended although it is not due")
	}
}
