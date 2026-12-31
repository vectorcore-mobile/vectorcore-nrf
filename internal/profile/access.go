package profile

import (
	"maps"
	"slices"
	"strings"
)

// Requester is the NF that asks about others: the req... attributes of a
// subscription (TS 29.510 §6.1.6.2.16), or the requester-... parameters of a
// discovery.
type Requester struct {
	ID      string // in lower case; "" is not known
	NFType  string // "" is not known
	FQDN    string
	SNSSAIs []SNSSAI
	PerPLMN []PLMNSNSSAIs
	PLMNs   []PLMN // those of the NRF if it named none
	SNPNs   []PLMN
}

// Allows tells if r may know of the NF, or of a service if s is not nil.
func (p *Profile) Allows(r *Requester, s *Service) bool { return p.refusal(r, s) == "" }

// refusal returns the "allowed..." attribute because of which r may not know of
// the NF, or of a service if s is not nil, or "". What r did not tell counts as not allowed if there is
// a restriction on it (§6.1.6.2.16 NOTE 2).
func (p *Profile) refusal(r *Requester, s *Service) string {
	a := p.Allowed
	if s != nil {
		// §6.1.6.2.3 NOTE 5: the list of the service prevails; without one that of the
		// NF applies.
		a.PLMNs = prevail(s.Allowed.PLMNs, a.PLMNs)
		a.SNPNs = prevail(s.Allowed.SNPNs, a.SNPNs)
		a.NFTypes = prevail(s.Allowed.NFTypes, a.NFTypes)
		a.NFDomains = prevail(s.Allowed.NFDomains, a.NFDomains)
		a.SNSSAIs = prevail(s.Allowed.SNSSAIs, a.SNSSAIs)
	}
	if a.NFTypes != nil && !slices.Contains(a.NFTypes, r.NFType) {
		return "allowedNfTypes"
	}
	if a.NFDomains != nil && (r.FQDN == "" || !slices.ContainsFunc(a.NFDomains, func(d Pattern) bool {
		return d.Match(r.FQDN) || d.Match(strings.ToLower(r.FQDN))
	})) {
		return "allowedNfDomains"
	}
	// §6.1.6.2.3, allowedPlmns: "the PLMN ID(s) registered in the NF Profile shall
	// be considered to be allowed". allowedSnpns: without it "no SNPN, other than
	// the SNPN(s) registered in the snpnList attribute".
	plmn := (len(r.PLMNs) > 0 || len(r.SNPNs) == 0) && (a.PLMNs == nil || overlap(a.PLMNs, r.PLMNs) || overlap(p.PLMNs, r.PLMNs))
	snpn := overlap(a.SNPNs, r.SNPNs) || overlap(p.SNPNs, r.SNPNs)
	if !plmn && !snpn {
		if len(r.PLMNs) == 0 {
			return "allowedSnpns"
		}
		return "allowedPlmns"
	}
	if a.SNSSAIs == nil || slices.ContainsFunc(a.SNSSAIs, func(x SNSSAI) bool {
		return slices.ContainsFunc(r.SNSSAIs, x.Overlaps) || slices.ContainsFunc(r.PerPLMN, func(q PLMNSNSSAIs) bool {
			return (a.PLMNs == nil || slices.Contains(a.PLMNs, q.PLMN) || slices.Contains(p.PLMNs, q.PLMN)) &&
				slices.ContainsFunc(q.SNSSAIs, x.Overlaps)
		})
	}) {
		return ""
	}
	return "allowedNssais"
}

// Unreadable returns the patterns in allowedNfDomains that Go cannot read. They
// match nothing, so nobody is allowed by them.
func (p *Profile) Unreadable() (list []string) {
	add := func(ds []Pattern) {
		for _, d := range ds {
			if !d.Known() {
				list = append(list, d.Source)
			}
		}
	}
	add(p.Allowed.NFDomains)
	for _, s := range p.Services {
		add(s.Allowed.NFDomains)
	}
	return list
}

// VisibleTo tells if r may know of the NF: the NF as a whole, or one of its
// services, allows it.
func (p *Profile) VisibleTo(r *Requester) bool {
	return p.Allows(r, nil) || slices.ContainsFunc(p.Services, func(s Service) bool { return p.Allows(r, &s) })
}

func prevail[T any](service, nf []T) []T {
	if service != nil {
		return service
	}
	return nf
}

func overlap[T comparable](a, b []T) bool {
	return slices.ContainsFunc(a, func(x T) bool { return slices.Contains(b, x) })
}

// noSD is the SD that stands for "no SD" (TS 23.003 §28.4.2).
const noSD = "ffffff"

// Overlaps tells if two S-NSSAIs, which can be ranges, have one in common.
func (s SNSSAI) Overlaps(t SNSSAI) bool {
	return s.SST == t.SST && (s.covers(t) || t.covers(s))
}

func (s SNSSAI) covers(t SNSSAI) bool {
	if plain(s.SD) == plain(t.SD) || s.WildcardSD {
		return true
	}
	return slices.ContainsFunc(s.SDRanges, func(r SDRange) bool {
		return t.SD != "" && r.Start <= t.SD && t.SD <= r.End ||
			slices.ContainsFunc(t.SDRanges, func(q SDRange) bool { return r.Start <= q.End && q.Start <= r.End })
	})
}

// supports tells if the NF serves the S-NSSAI. The lists for each PLMN override
// sNssais, and without both "the NF can serve any S-NSSAI" (§6.1.6.2.2). But the
// smfInfo prevails (§6.1.6.2.12 NOTE 1).
func (p *Profile) supports(s SNSSAI) bool {
	if len(p.SMF) > 0 {
		return slices.ContainsFunc(p.SMF, func(i SMFInfo) bool {
			return slices.ContainsFunc(i.Slices, func(x Slice) bool { return x.SNSSAI.Overlaps(s) })
		})
	}
	if p.hasSlices() { // and those of the other types: §6.1.6.2.13 NOTE 1, .77, .85, .91, .94
		return slices.ContainsFunc(p.Infos, func(i Info) bool {
			return slices.ContainsFunc(i.Slices, func(x Slice) bool { return x.SNSSAI.Overlaps(s) })
		})
	}
	if p.PerPLMN != nil {
		return slices.ContainsFunc(p.PerPLMN, func(x PLMNSNSSAIs) bool { return slices.ContainsFunc(x.SNSSAIs, s.Overlaps) })
	}
	return p.SNSSAIs == nil || slices.ContainsFunc(p.SNSSAIs, s.Overlaps)
}

// hidden are never shown to a consumer: "shall not be included in profile change
// notifications" (§6.1.6.2.2, §6.1.6.2.3), and not in the types of a discovery
// (§6.2.6.2.3, §6.2.6.2.4).
var hidden = []string{"allowedPlmns", "allowedSnpns", "allowedNfTypes", "allowedNfDomains", "allowedNssais"}

// view returns the profile for a consumer, with these services. more changes
// each service further.
func (p *Profile) view(r *Requester, services []*Service, serviceMap bool, more func(map[string]any, *Service)) map[string]any {
	drop := func(m map[string]any) map[string]any {
		m = maps.Clone(m)
		for _, k := range hidden {
			delete(m, k)
		}
		return m
	}
	doc := drop(p.doc)
	delete(doc, "nfServices")
	delete(doc, "nfServiceList")
	inMap, inList := map[string]any{}, []any{}
	for _, x := range services {
		v := drop(x.doc.(map[string]any))
		// "this IE should only contain the key-value pair of the map matching" the
		// consumer.
		only(v, "allowedOperationsPerNfType", r.NFType)
		only(v, "allowedOperationsPerNfInstance", r.ID)
		more(v, x)
		inMap[x.ID], inList = v, append(inList, v)
	}
	switch {
	case len(inList) == 0:
	case serviceMap:
		doc["nfServiceList"] = inMap
	default:
		doc["nfServices"] = inList
	}
	return doc
}

// only leaves one entry of a map, or none of the map.
func only(doc map[string]any, name, key string) {
	m, _ := doc[name].(map[string]any)
	delete(doc, name)
	for k, v := range m {
		if key != "" && strings.EqualFold(k, key) {
			doc[name] = map[string]any{k: v}
		}
	}
}

func (p *Profile) hasSlices() bool {
	return slices.ContainsFunc(p.Infos, func(i Info) bool { return i.Slices != nil })
}
