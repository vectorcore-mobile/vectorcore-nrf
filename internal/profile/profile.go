// Package profile reads, checks and changes NF profiles (TS 29.510 §6.1.6.2.2).
//
// A profile keeps every attribute it came with, also those we do not know:
// "those attributes shall be stored as part of the NF's profile data" (§5.2.2.2.2).
package profile

import (
	"errors"
	"fmt"
	"net/http"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/sbi"
)

// Limits bounds one profile. Every field is required.
type Limits struct {
	MaxBytes    int // as text, also after a change
	MaxDepth    int // objects and arrays inside each other
	MaxServices int
	MaxPatchOps int
}

func (l Limits) patch() jsondoc.Limits {
	return jsondoc.Limits{MaxDepth: l.MaxDepth, MaxOps: l.MaxPatchOps, MaxCopied: l.MaxBytes}
}

// Profile is a checked NF profile. It never changes: Patch makes a new one.
// Nothing reached through it may be written to.
type Profile struct {
	fields

	// WantsChanges: the NF takes an answer with only the changes (Annex B). It is
	// in the request only, and not part of what is stored.
	WantsChanges bool

	doc map[string]any
	raw []byte
}

// Parse reads the profile in a registration. The error is a *sbi.Problem.
func Parse(b []byte, l Limits) (*Profile, error) {
	if len(b) > l.MaxBytes {
		return nil, tooLarge("the profile may have %d bytes", l.MaxBytes)
	}
	doc, err := jsondoc.Decode(b, l.MaxDepth)
	if err != nil {
		return nil, malformed(err)
	}
	return build(doc, l)
}

func malformed(err error) *sbi.Problem {
	return &sbi.Problem{Status: http.StatusBadRequest, Cause: "INVALID_MSG_FORMAT", Detail: err.Error()}
}

// tooLarge: TS 29.500 §5.2.7.2 has 413 for a body "larger than the NF is able to
// process"; no other status is closer to our limits.
func tooLarge(format string, a ...any) *sbi.Problem {
	return &sbi.Problem{Status: http.StatusRequestEntityTooLarge, Detail: fmt.Sprintf(format, a...)}
}

// build checks a document and takes it over.
func build(v any, l Limits) (*Profile, error) {
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, malformed(errors.New("the NF profile must be an object"))
	}
	c := &check{what: "the NF profile"}
	o := object{at{c, "", true}, doc}
	p := &Profile{doc: doc, WantsChanges: optional(o, "nfProfileChangesSupportInd", boolean)}
	// §6.1.6.2.2: the first "shall be absent in the response", the second "in the
	// request to the NRF".
	delete(doc, "nfProfileChangesSupportInd")
	delete(doc, "nfProfileChangesInd")

	n := 0
	if m, ok := doc["nfServiceList"].(map[string]any); ok {
		n = len(m)
	}
	if a, ok := doc["nfServices"].([]any); ok {
		n += len(a)
	}
	if n > l.MaxServices {
		return nil, tooLarge("the profile may have %d services", l.MaxServices)
	}
	p.fields = readFields(o)
	if err := c.problem(); err != nil {
		return nil, err
	}
	var err error
	if p.raw, err = jsondoc.Encode(doc); err != nil {
		return nil, malformed(err)
	}
	return p, nil
}

// JSON returns the profile with the services as the NF sent them. Two profiles
// with the same text are equal.
func (p *Profile) JSON() []byte { return p.raw }

// Render returns the profile for an answer. §6.1.6.2.2 NOTE 15: with the
// Service-Map feature the services are in nfServiceList, otherwise in nfServices.
func (p *Profile) Render(serviceMap bool) ([]byte, error) {
	if len(p.Services) == 0 {
		return p.raw, nil
	}
	doc := make(map[string]any, len(p.doc))
	for k, v := range p.doc {
		doc[k] = v
	}
	delete(doc, "nfServices")
	delete(doc, "nfServiceList")
	if serviceMap {
		m := make(map[string]any, len(p.Services))
		for _, s := range p.Services {
			m[s.ID] = s.doc
		}
		doc["nfServiceList"] = m
	} else {
		a := make([]any, len(p.Services))
		for i, s := range p.Services {
			a[i] = s.doc
		}
		doc["nfServices"] = a
	}
	return jsondoc.Encode(doc)
}

// Patch returns the profile changed by a JSON Patch document. p stays as it is:
// "all the operations specified by the PATCH request body shall be executed
// atomically" (§5.2.2.3.1). The error is a *sbi.Problem.
func (p *Profile) Patch(b []byte, l Limits) (*Profile, error) {
	ops, err := jsondoc.ParsePatch(b, l.patch())
	if err != nil {
		return nil, malformed(err)
	}
	doc, err := jsondoc.Apply(p.doc, ops, l.patch())
	var failed *jsondoc.OpError
	switch {
	case errors.As(err, &failed):
		// §5.2.2.3.1: "another confliction [...] (e.g. to change value of a
		// non-existing IE)" is 409. The reason names the operation (TS 29.571
		// §5.2.4.6).
		return nil, &sbi.Problem{Status: http.StatusConflict, Detail: "the patch does not fit the NF profile",
			InvalidParams: []sbi.InvalidParam{{Param: failed.Path, Reason: failed.Error()}}}
	case err != nil:
		return nil, tooLarge("%s", err)
	}
	n, err := build(doc, l)
	if err != nil {
		return nil, err
	}
	if n.ID != p.ID {
		// The ID is the name of the resource. TS 29.500 table 5.2.7.2-1.
		return nil, &sbi.Problem{Status: http.StatusForbidden, Cause: "MODIFICATION_NOT_ALLOWED",
			Detail: "the ID of an NF instance cannot change", InvalidParams: []sbi.InvalidParam{{Param: "/nfInstanceId"}}}
	}
	// A profile can be a little over the limit already, by what the NRF added. Its
	// heartbeats must still work.
	if len(n.raw) > l.MaxBytes && len(n.raw) > len(p.raw) {
		return nil, tooLarge("the profile may have %d bytes", l.MaxBytes)
	}
	return n, nil
}
