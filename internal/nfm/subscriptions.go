package nfm

import (
	"net/http"

	"vectorcore-nrf/internal/sbi"
)

// subscribe creates a subscription (§5.2.2.5.2, §6.1.3.4.3.1).
func (s service) subscribe(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	body, release, ok := s.Bodies.Read(w, r, "application/json")
	if !ok {
		return
	}
	defer release()
	id, answer, err := s.Subs.Subscribe(body, sbi.PeerOf(r).Check)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Location", s.APIRoot+subscriptions+"/"+id)
	write(w, http.StatusCreated, "application/json", "", answer)
}

// extend changes the validity time (§5.2.2.5.6): 204 if the NF got the time it
// asked for, and 200 with the subscription if not.
func (s service) extend(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	body, release, ok := s.Bodies.Read(w, r, "application/json-patch+json")
	if !ok {
		return
	}
	defer release()
	answer, err := s.Subs.Extend(r.PathValue("subscriptionID"), body, sbi.PeerOf(r).Check)
	switch {
	case err != nil:
		s.fail(w, err)
	case answer == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		write(w, http.StatusOK, "application/json", "", answer)
	}
}

// unsubscribe removes a subscription (§5.2.2.7).
func (s service) unsubscribe(w http.ResponseWriter, r *http.Request) {
	if !noQuery(w, r) {
		return
	}
	if err := s.Subs.Unsubscribe(r.PathValue("subscriptionID"), sbi.PeerOf(r).Check); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
