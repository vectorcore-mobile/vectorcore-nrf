package profile

import (
	"encoding/json"
	"maps"
	"strconv"
	"time"

	"vectorcore-nrf/internal/jsondoc"
)

// Additions are what the NRF adds to a profile it stores.
type Additions struct {
	HeartBeatTimer int    // seconds; replaces the one of the NF
	PLMNs          []PLMN // used if the profile has no plmnList
	Now            time.Time
}

// Complete returns the profile with the additions. prev is what was stored for
// the NF before, or nil.
func (p *Profile) Complete(prev *Profile, a Additions, l Limits) (*Profile, error) {
	doc := maps.Clone(p.doc)
	doc["heartBeatTimer"] = json.Number(strconv.Itoa(a.HeartBeatTimer))
	// §6.1.6.2.2: "If not provided, PLMN ID(s) of the PLMN of the NRF are assumed
	// for the NF."
	if _, ok := doc["plmnList"]; !ok && len(a.PLMNs) > 0 {
		list := make([]any, len(a.PLMNs))
		for i, n := range a.PLMNs {
			list[i] = map[string]any{"mcc": n.MCC, "mnc": n.MNC}
		}
		doc["plmnList"] = list
	}

	var old map[string]any
	before := map[string]map[string]any{} // the services, by ID
	if prev != nil {
		old = prev.doc
		for _, s := range prev.Services {
			before[s.ID] = s.doc.(map[string]any)
		}
	}
	now := a.Now.UTC().Format(time.RFC3339)
	stampLoad(doc, old, now)
	service := func(v any) any {
		s := maps.Clone(v.(map[string]any))
		id, _ := s["serviceInstanceId"].(string)
		stampLoad(s, before[id], now)
		return s
	}
	if m, ok := doc["nfServiceList"].(map[string]any); ok {
		n := make(map[string]any, len(m))
		for k, v := range m {
			n[k] = service(v)
		}
		doc["nfServiceList"] = n
	}
	if list, ok := doc["nfServices"].([]any); ok {
		n := make([]any, len(list))
		for i, v := range list {
			n[i] = service(v)
		}
		doc["nfServices"] = n
	}
	n, err := build(doc, l)
	if err != nil {
		return nil, err
	}
	n.WantsChanges = p.WantsChanges
	return n, nil
}

// stampLoad sets loadTimeStamp in a profile or service: "If the NF did not
// provide a timestamp, the NRF should set it to the instant when the NRF received
// the message where the NF provided the latest load information" (§6.1.6.2.2,
// §6.1.6.2.3).
//
// A load that is the same as before keeps its time. Otherwise each heartbeat
// with a load would change the profile, and §5.2.2.3.2 wants no new entity tag
// "if no attribute is modified".
func stampLoad(m, old map[string]any, now string) {
	load, ok := m["load"]
	if !ok {
		return
	}
	stamp, stamped := m["loadTimeStamp"]
	oldLoad, had := old["load"]
	oldStamp, hadStamp := old["loadTimeStamp"]
	switch same := had && jsondoc.Equal(load, oldLoad); {
	case stamped && !(hadStamp && stamp == oldStamp):
		// A new time, from the NF.
	case same && hadStamp:
		m["loadTimeStamp"] = oldStamp
	default:
		m["loadTimeStamp"] = now
	}
}

// Suspended returns the profile with the status SUSPENDED.
func (p *Profile) Suspended() *Profile {
	n := *p
	n.Status = StatusSuspended
	n.doc = maps.Clone(p.doc)
	n.doc["nfStatus"] = StatusSuspended
	// Only trees that Encode has already written are in p.
	n.raw, _ = jsondoc.Encode(n.doc)
	return &n
}

// NFStatus (§6.1.6.3.7).
const (
	StatusRegistered = "REGISTERED"
	StatusSuspended  = "SUSPENDED"
)
