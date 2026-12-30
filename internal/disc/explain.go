package disc

import (
	"vectorcore-nrf/internal/profile"
)

// Verdict is what a query makes of one NF.
type Verdict struct {
	Profile  *profile.Profile
	Why      string   // it is not in the answer; "" if it is
	Services []string // the same for each service of the profile
}

// Explanation tells how the answer to a query comes about.
type Explanation struct {
	Query    *profile.Search
	Role     profile.Role // which AMFs a GUAMI is looked for in
	Matching int          // NFs that match, also if limits leave them out
	Returned int
	// Verdicts are first the NFs returned, in the order of the answer, and then the
	// others of the type asked for.
	Verdicts   []Verdict
	OtherTypes int // NFs of another type
}

// Explain answers a query as a discovery does, with the same code, and tells why
// each NF is in the answer or not. The error is a *sbi.Problem.
func (s *Service) Explain(query string) (*Explanation, error) {
	q, err := profile.ParseSearch(query, s.PLMNs)
	if err != nil {
		return nil, err
	}
	x := &Explanation{Query: q}
	verdict := func(p *profile.Profile, why string) Verdict { return Verdict{p, why, q.Refused(p)} }
	var others []Verdict
	list, preferred, role := s.find(q, func(p *profile.Profile, why string) {
		if p.Type != q.Target {
			x.OtherTypes++
			return
		}
		others = append(others, verdict(p, why))
	})
	_, n, err := s.answer(q, list, preferred)
	if err != nil {
		return nil, err
	}
	x.Role, x.Matching, x.Returned = role, len(list), n
	for i, m := range list {
		why := ""
		if i >= n {
			if why = "max-payload-size"; q.Limit > 0 && n == q.Limit {
				why = "limit"
			}
		}
		x.Verdicts = append(x.Verdicts, verdict(m.Profile, why))
	}
	x.Verdicts = append(x.Verdicts, others...)
	return x, nil
}
