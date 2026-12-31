// Package store keeps the registered NF instances and watches their heartbeats
// (TS 29.510 §5.2.2.2 to §5.2.2.4).
package store

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
)

// Config sets up a Store. Every field is required, but OnEvent.
type Config struct {
	// The heartbeat interval in seconds. An NF gets the one it proposes if it is
	// from MinHeartbeat to MaxHeartbeat, and otherwise Heartbeat.
	Heartbeat, MinHeartbeat, MaxHeartbeat int
	// Margin is how much later than the interval a heartbeat may come before the
	// NF is suspended.
	Margin time.Duration
	// RemoveAfter is how long an NF stays suspended before it is removed.
	RemoveAfter time.Duration
	PLMNs       []profile.PLMN // of this NRF

	Profile      profile.Limits
	MaxInstances int
	MaxBytes     int // of all profiles together, as text

	// OnEvent is told of every change, in order. It is called with the store
	// locked: it must not wait, and not call the store.
	OnEvent func(Event)
}

// Kind is what happened to an NF instance.
type Kind int

const (
	Registered   Kind = iota // Old is nil
	Changed                  // of the profile or its status
	Deregistered             // by the NF; New is nil
	Expired                  // removed after RemoveAfter; New is nil
)

// Event is one change. Old and New are the profiles as others saw and see them.
type Event struct {
	Kind     Kind
	Old, New *profile.Profile
}

// Instance is an NF instance at one moment.
type Instance struct {
	Profile *profile.Profile // as others see it: SUSPENDED without heartbeats
	ETag    string           // a strong validator of the profile, in quotes
	Contact time.Time        // the last registration, update or heartbeat
	Due     time.Time        // when it is suspended, or removed, without another
}

// Store is safe for concurrent use. Readers get profiles that never change.
type Store struct {
	cfg Config

	mu        sync.RWMutex
	instances map[string]*instance // by ID, in lower case
	bytes     int
}

type instance struct {
	// update is held by the one PUT or PATCH that is working on the instance. It
	// is taken before Store.mu, never while holding it.
	update sync.Mutex

	// The rest is under Store.mu.
	profile   *profile.Profile // as the NF wants it
	seen      Instance         // as others see it
	suspended bool
	removed   bool
	timer     *time.Timer
}

// New returns an empty store.
func New(cfg Config) *Store {
	if cfg.OnEvent == nil {
		cfg.OnEvent = func(Event) {}
	}
	return &Store{cfg: cfg, instances: map[string]*instance{}}
}

// Close stops the timers. The store must not be used after it.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.instances {
		e.timer.Stop()
	}
}

// Get returns one instance.
func (s *Store) Get(id string) (Instance, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.instances[strings.ToLower(id)]
	if !ok {
		return Instance{}, false
	}
	return e.seen, true
}

// All returns every instance, in the order of their IDs.
func (s *Store) All() []Instance {
	s.mu.RLock()
	out := make([]Instance, 0, len(s.instances))
	for _, e := range s.instances {
		out = append(out, e.seen)
	}
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Instance) int { return cmp.Compare(a.Profile.ID, b.Profile.ID) })
	return out
}

// Bytes returns the size of all profiles together, which MaxBytes limits.
func (s *Store) Bytes() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bytes
}

// Put registers an instance (§5.2.2.2.2) or replaces its profile (§5.2.2.3.1).
// created tells which. ifMatch is the If-Match header, or "". The error is a
// *sbi.Problem; the store is then unchanged.
func (s *Store) Put(p *profile.Profile, ifMatch string) (i Instance, created bool, err error) {
	for {
		e := s.find(p.ID)
		if e == nil {
			if ifMatch != "" { // RFC 9110 §13.1.1: there is no current representation
				return Instance{}, false, preconditionFailed()
			}
			n, err := s.complete(p, nil)
			if err != nil {
				return Instance{}, false, err
			}
			if i, ok, err := s.create(n); ok || err != nil {
				return i, ok, err
			}
			continue // another registration was faster
		}
		i, ok, err := s.replace(e, func(prev *profile.Profile) (*profile.Profile, error) {
			if !matches(ifMatch, s.tag(e)) {
				return nil, preconditionFailed()
			}
			return s.complete(p, prev)
		})
		if ok || err != nil {
			return i, false, err
		}
		// It was removed meanwhile: register it.
	}
}

// Patch changes a profile (§5.2.2.3.1); a heartbeat is one too (§5.2.2.3.2).
// Each one that succeeds counts as a sign of life, and ends a suspension.
// ifMatch is the If-Match header, or "". changed is false if the profile is the
// same as before. The error is a *sbi.Problem; the instance is then unchanged,
// and its time still runs.
func (s *Store) Patch(id, ifMatch string, patch []byte, allow func(*profile.Profile) error) (i Instance, changed bool, err error) {
	e := s.find(id)
	if e == nil {
		return Instance{}, false, notFound()
	}
	var before string
	i, ok, err := s.replace(e, func(prev *profile.Profile) (*profile.Profile, error) {
		if before = s.tag(e); !matches(ifMatch, before) {
			return nil, preconditionFailed()
		}
		n, err := prev.Patch(patch, s.cfg.Profile)
		if err != nil {
			return nil, err
		}
		if allow != nil {
			if err := allow(n); err != nil {
				return nil, err
			}
		}
		return s.complete(n, prev)
	})
	if err == nil && !ok {
		err = notFound()
	}
	return i, ok && i.ETag != before, err
}

// Remove deregisters an instance (§5.2.2.4.1).
func (s *Store) Remove(id, ifMatch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.instances[strings.ToLower(id)]
	if !ok {
		return notFound()
	}
	if !matches(ifMatch, e.seen.ETag) {
		return preconditionFailed()
	}
	s.remove(e, Deregistered)
	return nil
}

func notFound() error {
	return &sbi.Problem{Status: http.StatusNotFound, Detail: "no such NF instance"}
}

func preconditionFailed() error {
	return &sbi.Problem{Status: http.StatusPreconditionFailed, Detail: "the NF profile has another entity tag"}
}

func (s *Store) tag(e *instance) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return e.seen.ETag
}

// matches evaluates If-Match (RFC 9110 §13.1.1), or "" for none. Our tags have no commas, and a
// weak tag never matches (§8.8.3.2).
func matches(header, tag string) bool {
	if header == "" {
		return true
	}
	for t := range strings.SplitSeq(header, ",") {
		if t = strings.TrimSpace(t); t == "*" || t == tag {
			return true
		}
	}
	return false
}

func (s *Store) find(id string) *instance {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.instances[strings.ToLower(id)]
}

// complete adds what the NRF adds. It can take a while for a large profile, so
// it is not called with the store locked.
func (s *Store) complete(p, prev *profile.Profile) (*profile.Profile, error) {
	// §6.1.6.2.2, heartBeatTimer: "If the proposed heartbeat time is acceptable by
	// the NRF based on the local configuration, it shall use the same value as in
	// the registration request; otherwise the NRF shall override the value".
	t := p.HeartBeatTimer
	if t < s.cfg.MinHeartbeat || t > s.cfg.MaxHeartbeat {
		t = s.cfg.Heartbeat
	}
	return p.Complete(prev, profile.Additions{HeartBeatTimer: t, PLMNs: s.cfg.PLMNs, Now: time.Now()}, s.cfg.Profile)
}

// create stores a new instance. ok is false if there is one with the ID.
func (s *Store) create(p *profile.Profile) (i Instance, ok bool, err error) {
	tag := etag(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.instances[p.ID] != nil {
		return Instance{}, false, nil
	}
	if len(s.instances) >= s.cfg.MaxInstances {
		return Instance{}, false, full()
	}
	if err := s.reserve(len(p.JSON())); err != nil {
		return Instance{}, false, err
	}
	e := &instance{}
	e.timer = time.AfterFunc(time.Hour, func() { s.due(e) }) // set by alive
	s.instances[p.ID] = e
	s.alive(e, p, tag)
	s.cfg.OnEvent(Event{Kind: Registered, New: p})
	return e.seen, true, nil
}

// replace stores what change makes of the profile of e. ok is false if e was
// removed. If there is an error nothing changes.
func (s *Store) replace(e *instance, change func(prev *profile.Profile) (*profile.Profile, error)) (i Instance, ok bool, err error) {
	e.update.Lock()
	defer e.update.Unlock()
	s.mu.RLock()
	prev, removed := e.profile, e.removed
	s.mu.RUnlock()
	if removed {
		return Instance{}, false, nil
	}
	p, err := change(prev)
	if err != nil {
		return Instance{}, false, err
	}
	tag := etag(p)

	s.mu.Lock()
	defer s.mu.Unlock()
	if e.removed {
		return Instance{}, false, nil
	}
	if err := s.reserve(len(p.JSON()) - len(prev.JSON())); err != nil {
		return Instance{}, false, err
	}
	old := e.seen
	s.alive(e, p, tag)
	if old.ETag != tag {
		s.cfg.OnEvent(Event{Kind: Changed, Old: old.Profile, New: p})
	}
	return e.seen, true, nil
}

// reserve counts n more bytes of profiles, if there is room.
func (s *Store) reserve(n int) error {
	if n > 0 && s.bytes+n > s.cfg.MaxBytes {
		return full()
	}
	s.bytes += n
	return nil
}

// full: TS 29.500 table 5.2.7.2-1, "rejected due to insufficient resources".
func full() error {
	return &sbi.Problem{Status: http.StatusInternalServerError, Cause: "INSUFFICIENT_RESOURCES", Detail: "the NRF has no room for more NF profiles"}
}

// alive notes a sign of life of e, whose profile is now p.
func (s *Store) alive(e *instance, p *profile.Profile, tag string) {
	wait := time.Duration(p.HeartBeatTimer)*time.Second + s.cfg.Margin
	now := time.Now()
	e.profile, e.suspended = p, false
	e.seen = Instance{Profile: p, ETag: tag, Contact: now, Due: now.Add(wait)}
	e.timer.Reset(wait)
}

// due is called when the time of e is over. "When the NRF detects that a given
// NF has not updated its profile for a configurable amount of time (longer than
// the heart-beat interval), the NRF changes the status of the NF to SUSPENDED"
// (§5.2.2.3.2). Removing it later is our choice: the text says nothing about it.
func (s *Store) due(e *instance) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if e.removed || now.Before(e.seen.Due) { // a heartbeat came just before us
		return
	}
	if e.suspended {
		s.remove(e, Expired)
		return
	}
	old := e.seen.Profile
	e.suspended = true
	e.seen.Due = now.Add(s.cfg.RemoveAfter)
	e.timer.Reset(s.cfg.RemoveAfter)
	if old.Status == profile.StatusSuspended { // the NF said so itself
		return
	}
	e.seen.Profile = old.Suspended()
	e.seen.ETag = etag(e.seen.Profile)
	s.cfg.OnEvent(Event{Kind: Changed, Old: old, New: e.seen.Profile})
}

func (s *Store) remove(e *instance, kind Kind) {
	e.timer.Stop()
	e.removed = true
	s.bytes -= len(e.profile.JSON())
	delete(s.instances, e.profile.ID)
	s.cfg.OnEvent(Event{Kind: kind, Old: e.seen.Profile})
}

// etag makes a strong validator (§6.1.2.2.4): the same profile has the same tag,
// also after a restart.
func etag(p *profile.Profile) string {
	h := sha256.Sum256(p.JSON())
	return fmt.Sprintf(`"%x"`, h[:16])
}
