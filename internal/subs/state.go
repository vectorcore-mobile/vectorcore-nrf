package subs

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"vectorcore-nrf/internal/profile"
)

// The state file keeps what cannot be learned again after a restart. An NF whose
// heartbeat gets 404 registers again, but it may go on using its old
// subscription: Open5GS does (nf_status_subscription_exists in lib/sbi/nf-sm.c,
// 157f611). The NFs are in it so that the subscribers can be told of those that
// do not come back, and not of those that come back unchanged.
type state struct {
	Version       int                 `json:"version"`
	NFInstanceID  string              `json:"nfInstanceId"`
	Subscriptions []savedSubscription `json:"subscriptions"`
	NFs           []json.RawMessage   `json:"nfs"`
}

type savedSubscription struct {
	ID        string          `json:"id"`
	Expires   time.Time       `json:"expires"`
	OnlyBasic bool            `json:"onlyBasic,omitempty"`
	Data      json.RawMessage `json:"data"`
}

const stateVersion = 1

// saveInterval is the shortest time between two writes.
const saveInterval = time.Second

// takeLock makes sure that no other NRF uses the state file. The system frees the
// lock when the program ends, however it ends.
func (m *Manager) takeLock() error {
	f, err := os.OpenFile(m.cfg.StateFile+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("state file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return fmt.Errorf("state file: %s is in use by another NRF: %w", m.cfg.StateFile, err)
	}
	m.lock = f
	return nil
}

// load reads the state file. A damaged one is put aside.
func (m *Manager) load() error {
	b, err := os.ReadFile(m.cfg.StateFile)
	var st state
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("state file: %w", err)
	default:
		if err = json.Unmarshal(b, &st); err == nil && st.Version != stateVersion {
			err = fmt.Errorf("version %d is not known", st.Version)
		}
		if err != nil {
			aside := fmt.Sprintf("%s.damaged-%d", m.cfg.StateFile, time.Now().Unix())
			m.cfg.Log.Error("the state file is damaged: starting without it", "err", err, "kept as", aside)
			if err := os.Rename(m.cfg.StateFile, aside); err != nil {
				return fmt.Errorf("state file: %w", err)
			}
			st = state{}
		}
	}
	m.instanceID = m.cfg.InstanceID
	if m.instanceID == "" {
		m.instanceID = st.NFInstanceID
	}
	if m.instanceID == "" {
		m.instanceID = newUUID()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, x := range st.Subscriptions {
		d, err := profile.ParseSubscription(x.Data, 1000, m.cfg.PLMNs) // it was checked when it came
		if err != nil {
			m.cfg.Log.Error("a subscription in the state file cannot be used", "subscription", x.ID, "err", err)
			continue
		}
		if x.Expires.After(now) {
			m.add(x.ID, d, x.Expires).onlyBasic = x.OnlyBasic
		}
	}
	for _, x := range st.NFs {
		p, err := profile.Parse(x, profile.Limits{MaxBytes: 1 << 30, MaxDepth: 1000, MaxServices: 1 << 20, MaxPatchOps: 1})
		if err != nil {
			m.cfg.Log.Error("an NF in the state file cannot be used", "err", err)
			continue
		}
		m.told[p.ID] = p
		m.away[p.ID] = true
		// It has the grace time to come back, and at least its heartbeat interval.
		grace := m.cfg.Grace + time.Duration(p.HeartBeatTimer)*time.Second
		m.work.Go(func() { m.missing(p.ID, grace) })
	}
	return nil
}

// missing tells the subscribers that an NF from before the restart is gone, if
// it has not registered again in time.
func (m *Manager) missing(id string, grace time.Duration) {
	select {
	case <-time.After(grace):
	case <-m.ctx.Done():
		return
	}
	m.queueMu.Lock()
	defer m.queueMu.Unlock()
	if m.away[id] {
		delete(m.away, id)
		m.cfg.Log.Warn("NF did not come back after the restart", "nf", id)
		m.enqueue(id, nil)
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80 // version 4
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// saver writes the state file when it is old.
func (m *Manager) saver() {
	for {
		select {
		case <-m.dirty:
		case <-m.ctx.Done():
			return // Close writes it
		}
		if err := m.save(); err != nil {
			m.cfg.Log.Error("the state file was not written, trying again", "err", err)
			notify(m.dirty)
		}
		select {
		case <-time.After(saveInterval):
		case <-m.ctx.Done():
			return
		}
	}
}

// save writes the state file: a new file first, which then takes the place of
// the old one, so that there is always a complete one.
func (m *Manager) save() error {
	st := state{Version: stateVersion, NFInstanceID: m.instanceID}
	m.mu.Lock()
	subs := make([]*subscriber, 0, len(m.subs))
	for _, s := range m.subs {
		subs = append(subs, s)
		st.Subscriptions = append(st.Subscriptions, savedSubscription{ID: s.id, Expires: s.expires})
	}
	for _, p := range m.told {
		st.NFs = append(st.NFs, p.JSON())
	}
	m.mu.Unlock()
	for i, s := range subs {
		st.Subscriptions[i].Data = s.data.JSON()
		s.mu.Lock()
		st.Subscriptions[i].OnlyBasic = s.onlyBasic
		s.mu.Unlock()
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return replaceFile(m.cfg.StateFile, b)
}

func replaceFile(path string, b []byte) (err error) {
	// Always the same name, so that crashes do not leave more and more files.
	f, err := os.OpenFile(path+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
