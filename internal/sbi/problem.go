package sbi

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Problem is the body of an error answer: ProblemDetails (TS 29.571 §5.2.4.1).
type Problem struct {
	Title         string         `json:"title,omitempty"`
	Status        int            `json:"status,omitempty"`
	Detail        string         `json:"detail,omitempty"`
	Cause         string         `json:"cause,omitempty"`
	InvalidParams []InvalidParam `json:"invalidParams,omitempty"`
}

// Error makes a *Problem an error, for functions whose errors are answers.
func (p *Problem) Error() string {
	s := strings.TrimSpace(http.StatusText(p.Status) + " " + p.Cause + ": " + p.Detail)
	for _, i := range p.InvalidParams {
		s += "; " + i.Param + " " + i.Reason
	}
	return s
}

// InvalidParam names one wrong attribute, header or query parameter. For an
// attribute, Param is a JSON Pointer, and otherwise "header: " or "query: " and
// the name (TS 29.571 §5.2.4.6).
type InvalidParam struct {
	Param  string `json:"param"`
	Reason string `json:"reason,omitempty"`
}

// WriteProblem answers with an error (TS 29.501 §4.8.2).
func WriteProblem(w http.ResponseWriter, p Problem) {
	if p.Title == "" {
		p.Title = http.StatusText(p.Status)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
