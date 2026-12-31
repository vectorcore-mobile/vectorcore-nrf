// Package subs keeps the subscriptions to NF instances and sends the
// notifications (TS 29.510 §5.2.2.5 to §5.2.2.7).
//
// An event goes from the store to a queue that never waits, from there to every
// subscriber it concerns, and each subscriber has a goroutine of its own while
// there is something to send. So a slow or dead subscriber holds up nobody.
//
// The queues hold one entry for each NF instance: what the subscriber was told
// last, and what is true now. If more changes come than it can take, it is told
// the result and not every step. No final state is lost, and no queue is longer
// than the number of NFs.
package subs

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
)

// NRFFeatures are the features of Nnrf_NFManagement we have (§6.1.9):
// Service-Map (1) and Inter-Plmn-Fqdn (3).
const NRFFeatures = "5"

// Config sets up a Manager. Every field is required, but Client.
type Config struct {
	APIRoot string // the start of our URIs, without "/" at the end
	PLMNs   []profile.PLMN

	Validity         time.Duration // the longest an NF gets, and what it gets if it does not ask
	MaxSubscriptions int
	MaxBytes         int // of one subscription
	MaxDepth         int
	AllowAll         bool // subscriptions without a condition

	// LoadChange is how much a load must change to be told, if nothing else does.
	LoadChange int
	// Grace is how long after a start the NFs from the state file have to come back.
	Grace time.Duration

	Timeout      time.Duration // of one notification
	RetryMax     time.Duration // the longest wait between two attempts
	PingInterval time.Duration

	StateFile  string
	InstanceID string // of this NRF; "" for the one in the state file, or a new one

	// Find returns a registered NF. It is not called from Event.
	Find func(id string) (*profile.Profile, bool)
	Log  *slog.Logger

	// TLS is for notifications to an https URI; nil for the CAs of the system and no
	// certificate of ours.
	TLS *tls.Config
	// Client sends the notifications; nil for one that is right for the SBI.
	Client *http.Client
}

// Manager is safe for concurrent use.
type Manager struct {
	cfg        Config
	instanceID string
	Sent       Sent
	ctx        context.Context
	cancel     context.CancelFunc
	work       sync.WaitGroup

	// The queue of events: the latest profile of each NF, nil if it is gone. It has
	// its own lock, held only for a moment, as Event is called by the store.
	queueMu sync.Mutex
	queue   map[string]*profile.Profile
	order   []string
	wake    chan struct{}
	// away are the NFs from before a restart that have not come back.
	away map[string]bool

	mu   sync.Mutex
	subs map[string]*subscriber
	// told is what the subscribers know of each NF.
	told map[string]*profile.Profile

	dirty chan struct{} // the state file is old
	lock  *os.File      // held while we use the state file
}

// Sent counts the attempts to send a notification, since start.
type Sent struct {
	Delivered, Refused atomic.Uint64
	Failed             atomic.Uint64 // to be tried again
}

// New reads the state file and starts. It fails if the file cannot be written.
func New(cfg Config) (*Manager, error) {
	if cfg.Client == nil {
		cfg.Client = newClient(cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{cfg: cfg, ctx: ctx, cancel: cancel, queue: map[string]*profile.Profile{}, wake: make(chan struct{}, 1),
		subs: map[string]*subscriber{}, told: map[string]*profile.Profile{}, away: map[string]bool{}, dirty: make(chan struct{}, 1)}
	if err := m.takeLock(); err != nil {
		cancel()
		return nil, err
	}
	if err := m.load(); err != nil {
		cancel()
		m.lock.Close()
		return nil, err
	}
	if err := m.save(); err != nil {
		m.Close()
		return nil, err
	}
	m.work.Go(m.dispatch)
	m.work.Go(m.saver)
	return m, nil
}

// InstanceID returns the NF instance ID of this NRF.
func (m *Manager) InstanceID() string { return m.instanceID }

// Close stops sending and writes the state file.
func (m *Manager) Close() {
	m.cancel()
	m.mu.Lock()
	for _, s := range m.subs {
		s.expiry.Stop()
	}
	m.mu.Unlock()
	m.work.Wait()
	if err := m.save(); err != nil {
		m.cfg.Log.Error("the state file was not written", "err", err)
	}
	m.lock.Close()
}

func notify(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default: // there is a wake-up already
	}
}

// Event takes a change from the store. It does not wait.
func (m *Manager) Event(e store.Event) {
	p := e.New
	id := ""
	if p != nil {
		id = p.ID
	} else {
		id = e.Old.ID
	}
	m.queueMu.Lock()
	defer m.queueMu.Unlock()
	delete(m.away, id)
	m.enqueue(id, p)
}

// enqueue is called with m.queueMu locked.
func (m *Manager) enqueue(id string, p *profile.Profile) {
	if _, there := m.queue[id]; !there {
		m.order = append(m.order, id)
	}
	m.queue[id] = p
	notify(m.wake)
}

func (m *Manager) next() (id string, p *profile.Profile, ok bool) {
	m.queueMu.Lock()
	defer m.queueMu.Unlock()
	if len(m.order) == 0 {
		m.order = nil // frees the memory of a long queue
		return "", nil, false
	}
	id = m.order[0]
	m.order = m.order[1:]
	p = m.queue[id]
	delete(m.queue, id)
	return id, p, true
}

func (m *Manager) dispatch() {
	for {
		for {
			id, p, ok := m.next()
			if !ok || m.ctx.Err() != nil {
				break
			}
			m.spread(id, p)
		}
		select {
		case <-m.wake:
		case <-m.ctx.Done():
			return
		}
	}
}

// spread tells the subscribers what is new about an NF.
func (m *Manager) spread(id string, p *profile.Profile) {
	m.mu.Lock()
	old := m.told[id]
	if old == nil && p == nil {
		m.mu.Unlock()
		return
	}
	if old != nil && p != nil {
		// §6.1.6.2.16 NOTE 3: notifications about loads "may be limited by the NRF via
		// appropriate configuration (e.g. granularity threshold)". What was told last
		// stays, so that many small steps are not missed.
		if only, most := profile.LoadChange(old, p); only && most < m.cfg.LoadChange {
			m.mu.Unlock()
			return
		}
	}
	if p != nil {
		m.told[id] = p
	} else {
		delete(m.told, id)
	}
	all := make([]*subscriber, 0, len(m.subs))
	for _, s := range m.subs {
		all = append(all, s)
	}
	m.mu.Unlock()
	notify(m.dirty)
	for _, s := range all {
		s.offer(id, old, p)
	}
}

func problem(status int, cause, detail string) error {
	return &sbi.Problem{Status: status, Cause: cause, Detail: detail}
}

// Subscribe creates a subscription (§5.2.2.5.2). It returns the ID and the
// answer. The error is a *sbi.Problem.
func (m *Manager) Subscribe(body []byte, allow func(id, nfType string) error) (id string, answer []byte, err error) {
	if len(body) > m.cfg.MaxBytes {
		return "", nil, problem(http.StatusRequestEntityTooLarge, "", "the subscription is too large")
	}
	d, err := profile.ParseSubscription(body, m.cfg.MaxDepth, m.cfg.PLMNs)
	if err != nil {
		return "", nil, err
	}
	if err := allow(d.Requester.ID, d.Requester.NFType); err != nil {
		return "", nil, err
	}
	switch {
	case d.Cond == nil && !m.cfg.AllowAll:
		// §6.1.6.2.16 NOTE 1: "it should be authorized by NRF under very strict
		// policies".
		return "", nil, problem(http.StatusForbidden, "SUBSCRIPTION_NOT_ALLOWED", "a subscription to all NFs is not allowed here: subscrCond is needed")
	case d.Cond != nil && d.Cond.InstanceID != "":
		p, ok := m.known(d.Cond.InstanceID)
		if !ok { // §6.1.7.3
			return "", nil, problem(http.StatusNotFound, "NF_NOT_FOUND", "no such NF instance")
		}
		if !p.VisibleTo(&d.Requester) {
			return "", nil, problem(http.StatusForbidden, "SUBSCRIPTION_NOT_ALLOWED", "the NF instance does not allow it")
		}
	}
	// §6.1.6.2.16: the ID must not have a hyphen.
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	id = hex.EncodeToString(raw)
	expires := m.validity(d.Validity)

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.subs) >= m.cfg.MaxSubscriptions {
		return "", nil, problem(http.StatusInternalServerError, "INSUFFICIENT_RESOURCES", "the NRF has no room for more subscriptions")
	}
	if answer, err = d.Answer(id, expires, NRFFeatures); err != nil {
		return "", nil, err
	}
	m.add(id, d, expires)
	notify(m.dirty)
	return id, answer, nil
}

// known finds an NF, also one from before a restart that is not back yet.
func (m *Manager) known(id string) (*profile.Profile, bool) {
	if p, ok := m.cfg.Find(id); ok {
		return p, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.told[id]
	return p, ok
}

// validity decides how long a subscription lasts: as long as the NF asks for, up
// to our limit. Whole seconds, as Open5GS counts in them.
func (m *Manager) validity(asked *time.Time) time.Time {
	now := time.Now()
	most := now.Add(m.cfg.Validity)
	if asked != nil && asked.After(now) && !asked.After(most) {
		return *asked
	}
	return most.Truncate(time.Second)
}

// add is called with m.mu locked.
func (m *Manager) add(id string, d *profile.Subscription, expires time.Time) *subscriber {
	ctx, cancel := context.WithCancel(m.ctx)
	s := &subscriber{m: m, id: id, data: d, ctx: ctx, cancel: cancel, expires: expires, pending: map[string]change{}}
	s.expiry = time.AfterFunc(time.Until(expires), func() { m.expire(s) })
	m.subs[id] = s
	return s
}

func (m *Manager) expire(s *subscriber) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.subs[s.id] != s || m.ctx.Err() != nil {
		return
	}
	if left := time.Until(s.expires); left > 0 { // it was extended just before us
		s.expiry.Reset(left)
		return
	}
	m.cfg.Log.Info("subscription expired", "subscription", s.id, "uri", s.data.URI)
	m.drop(s)
}

func (m *Manager) drop(s *subscriber) {
	s.expiry.Stop()
	s.cancel()
	delete(m.subs, s.id)
	notify(m.dirty)
}

func notFound() error {
	return problem(http.StatusNotFound, "SUBSCRIPTION_NOT_FOUND", "no such subscription")
}

// Extend changes the validity time (§5.2.2.5.6). answer is nil if the NF got
// what it asked for. The error is a *sbi.Problem.
func (m *Manager) Extend(id string, patch []byte, allow func(id, nfType string) error) (answer []byte, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.subs[id]
	if !ok {
		return nil, notFound()
	}
	if err := allow(s.data.Requester.ID, s.data.Requester.NFType); err != nil {
		return nil, err
	}
	asked, err := profile.ParseValidity(patch)
	if err != nil {
		return nil, err
	}
	expires := m.validity(&asked)
	if !expires.Equal(asked) {
		if answer, err = s.data.Answer(id, expires, NRFFeatures); err != nil {
			return nil, err
		}
	}
	s.expires = expires
	s.expiry.Reset(time.Until(expires))
	notify(m.dirty)
	return answer, nil
}

// Unsubscribe removes a subscription (§5.2.2.7). The error is a *sbi.Problem.
func (m *Manager) Unsubscribe(id string, allow func(id, nfType string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.subs[id]
	if !ok {
		return notFound()
	}
	if err := allow(s.data.Requester.ID, s.data.Requester.NFType); err != nil {
		return err
	}
	m.drop(s)
	return nil
}

// Info is the state of a subscription.
type Info struct {
	ID        string
	Data      *profile.Subscription
	Expires   time.Time
	Pending   int  // NFs it is still to be told about
	OnlyBasic bool // DEV-001 and DEV-002 are in use for it
	Last      *Delivery
}

// List returns up to limit subscriptions from offset, in the order of their IDs,
// and how many there are.
func (m *Manager) List(offset, limit int) (list []Info, total int) {
	m.mu.Lock()
	ids := slices.Sorted(maps.Keys(m.subs))
	total = len(ids)
	ids = ids[min(offset, total):]
	ids = ids[:min(limit, len(ids))]
	subs := make([]*subscriber, len(ids))
	for i, id := range ids {
		s := m.subs[id]
		subs[i] = s
		list = append(list, Info{ID: id, Data: s.data, Expires: s.expires})
	}
	m.mu.Unlock()
	for i, s := range subs {
		s.mu.Lock()
		list[i].Pending, list[i].OnlyBasic, list[i].Last = len(s.pending), s.onlyBasic, s.last
		s.mu.Unlock()
	}
	return list, total
}

// Pending returns how many changes wait to be sent, for all subscribers together.
func (m *Manager) Pending() (n int) {
	m.mu.Lock()
	all := slices.Collect(maps.Values(m.subs))
	m.mu.Unlock()
	for _, s := range all {
		s.mu.Lock()
		n += len(s.pending)
		s.mu.Unlock()
	}
	return n
}

// Count returns the number of subscriptions.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.subs)
}

// change is what a subscriber knows of an NF, and what is true now. nil is an NF
// that is not registered.
type change struct{ old, new *profile.Profile }

type subscriber struct {
	m      *Manager
	id     string
	data   *profile.Subscription
	ctx    context.Context
	cancel context.CancelFunc

	// Under Manager.mu.
	expires time.Time
	expiry  *time.Timer

	mu      sync.Mutex
	pending map[string]change
	order   []string
	working bool
	// onlyBasic: the subscriber knows only NF_REGISTERED and NF_DEREGISTERED.
	onlyBasic bool
	last      *Delivery
}

// offer queues a change if it concerns the subscriber.
func (s *subscriber) offer(id string, old, new *profile.Profile) {
	concerns := s.data.Covers(old) || s.data.Covers(new)
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, there := s.pending[id]; there {
		c.new = new
		s.pending[id] = c
		if c.old == nil && c.new == nil { // came and went before we could tell
			s.forget(id)
		}
		return
	}
	if !concerns || s.ctx.Err() != nil {
		return
	}
	s.pending[id] = change{old, new}
	s.order = append(s.order, id)
	if !s.working {
		s.working = true
		s.m.work.Go(s.run)
	}
}

func (s *subscriber) forget(id string) {
	delete(s.pending, id)
	s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
}

func (s *subscriber) take() (id string, c change, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.order) == 0 || s.ctx.Err() != nil {
		s.working = false
		return "", c, false
	}
	id = s.order[0]
	c = s.pending[id]
	delete(s.pending, id)
	s.order = s.order[1:]
	return id, c, true
}

// back puts a change that was not delivered in front again.
func (s *subscriber) back(id string, c change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if newer, there := s.pending[id]; there {
		c.new = newer.new
		s.forget(id)
	}
	if c.old == nil && c.new == nil {
		return
	}
	s.pending[id] = c
	s.order = slices.Insert(s.order, 0, id)
}

// run sends what is pending, one after the other, until there is no more.
func (s *subscriber) run() {
	wait := time.Second
	for {
		id, c, ok := s.take()
		if !ok {
			return
		}
		if s.tell(c) {
			wait = time.Second
			continue
		}
		s.back(id, c)
		select {
		case <-time.After(wait):
		case <-s.ctx.Done():
		}
		wait = min(2*wait, s.m.cfg.RetryMax)
	}
}

// tell sends the notification for a change. It returns false if it should be
// tried again.
func (s *subscriber) tell(c change) bool {
	s.mu.Lock()
	basic := s.onlyBasic
	s.mu.Unlock()
	if basic {
		n := s.basic(c)
		return n == nil || s.send(n) != again
	}
	n := s.standard(c)
	if n == nil {
		return true
	}
	switch result := s.send(n); {
	case result == again:
		return false
	case result != http.StatusBadRequest || n.event != changed:
		return true
	}
	// DEVIATION(DEV-001): Open5GS NFs answer 400 to NF_PROFILE_CHANGED. Such a subscriber gets NF_REGISTERED again.
	// DEVIATION(DEV-002): and NF_DEREGISTERED for an NF that is SUSPENDED.
	if n = s.basic(c); n == nil {
		return true
	}
	switch result := s.send(n); {
	case result == again:
		return false
	case result == http.StatusBadRequest: // it is something else it does not like
		return true
	}
	s.m.cfg.Log.Info("the subscriber does not know NF_PROFILE_CHANGED: it gets NF_REGISTERED and NF_DEREGISTERED instead",
		"subscription", s.id, "uri", s.data.URI)
	s.mu.Lock()
	s.onlyBasic = true
	s.mu.Unlock()
	notify(s.m.dirty)
	return true
}

const (
	registered   = "NF_REGISTERED"
	deregistered = "NF_DEREGISTERED"
	changed      = "NF_PROFILE_CHANGED"
)

// notification is the NotificationData (§6.1.6.2.17) of one event.
type notification struct {
	event, condition string
	id               string
	profile          map[string]any // or nil
}

// standard makes the notification that the text asks for (§5.2.2.6.2), or nil if
// there is nothing to tell.
func (s *subscriber) standard(c change) *notification {
	was, is := s.data.Covers(c.old), s.data.Covers(c.new)
	switch {
	case !was && !is:
		return nil
	case c.old == nil:
		return s.wanted(registered, &notification{event: registered, id: c.new.ID, profile: s.data.View(c.new)})
	case c.new == nil:
		return s.wanted(deregistered, &notification{event: deregistered, id: c.old.ID})
	case !was: // NOTE 3: with the full profile
		return s.wanted(changed, &notification{changed, "NF_ADDED", c.new.ID, s.data.View(c.new)})
	case !is: // NOTE 3: "The NRF should include the IE with less information"
		return s.wanted(changed, &notification{changed, "NF_REMOVED", c.old.ID, profile.Trace(c.old)})
	}
	view := s.data.View(c.new)
	if !s.data.Changed(s.data.View(c.old), view) {
		return nil
	}
	return s.wanted(changed, &notification{event: changed, id: c.new.ID, profile: view})
}

// basic makes the notification for a subscriber that knows only NF_REGISTERED
// and NF_DEREGISTERED. It does not know of an NF that is not REGISTERED.
func (s *subscriber) basic(c change) *notification {
	usable := func(p *profile.Profile) bool { return s.data.Covers(p) && p.Status == profile.StatusRegistered }
	was, is := usable(c.old), usable(c.new)
	switch {
	case is:
		reason := registered
		if c.old != nil {
			reason = changed
		}
		view := s.data.View(c.new)
		if was && !s.data.Changed(s.data.View(c.old), view) {
			return nil
		}
		return s.wanted(reason, &notification{event: registered, id: c.new.ID, profile: view})
	case was:
		reason := deregistered
		if c.new != nil {
			reason = changed
		}
		return s.wanted(reason, &notification{event: deregistered, id: c.old.ID})
	}
	return nil
}

func (s *subscriber) wanted(event string, n *notification) *notification {
	if !s.data.Wants(event) {
		return nil
	}
	return n
}

// uri returns the URI of an NF instance.
func (m *Manager) uri(id string) string {
	return strings.Join([]string{m.cfg.APIRoot, "nnrf-nfm/v1/nf-instances", id}, "/")
}
