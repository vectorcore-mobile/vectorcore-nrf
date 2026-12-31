package subs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"vectorcore-nrf/internal/jsondoc"
)

// newClient makes the client for notifications. The subscriber chose the URI, so
// it follows no redirect and uses no proxy, and everything has a limit.
func newClient(cfg Config) *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true) // TS 29.500 §5.2.1, with prior knowledge
	p.SetHTTP2(true)            // for https
	return &http.Client{
		Timeout:       cfg.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Protocols:       &p,
			TLSClientConfig: cfg.TLS,
			DialContext:     (&net.Dialer{Timeout: cfg.Timeout}).DialContext,
			// TS 29.500 §5.2.6: a client shall be able to test a connection with PING, not
			// "more often than every 60 s". This one is sent only if nothing else comes.
			HTTP2:                  &http.HTTP2Config{SendPingTimeout: cfg.PingInterval, PingTimeout: cfg.Timeout},
			TLSHandshakeTimeout:    cfg.Timeout,
			IdleConnTimeout:        5 * time.Minute,
			MaxIdleConnsPerHost:    2,
			MaxResponseHeaderBytes: 16 << 10,
			DisableCompression:     true,
		},
	}
}

// again is the result of send if the subscriber could not be reached, or could
// not handle the notification now.
const again = 0

// Delivery is the result of sending one notification.
type Delivery struct {
	Time   time.Time
	Event  string
	NF     string
	Status int    // of the answer, or 0
	Error  string // why there was none
}

// send sends a notification and returns the status of the answer, or again.
func (s *subscriber) send(n *notification) int {
	status, result, failure := s.post(n)
	if s.ctx.Err() != nil {
		return result
	}
	switch {
	case result == again:
		s.m.Sent.Failed.Add(1)
	case result < 300:
		s.m.Sent.Delivered.Add(1)
	default:
		s.m.Sent.Refused.Add(1)
	}
	s.mu.Lock()
	s.last = &Delivery{Time: time.Now(), Event: n.event, NF: n.id, Status: status, Error: failure}
	s.mu.Unlock()
	return result
}

// post returns the status of the answer, what send returns, and an error.
func (s *subscriber) post(n *notification) (status, result int, failure string) {
	m := map[string]any{"event": n.event, "nfInstanceUri": s.m.uri(n.id), "subscriptionContext": s.data.Context(s.id)}
	if n.condition != "" {
		m["conditionEvent"] = n.condition
	}
	if n.profile != nil {
		m["nfProfile"] = n.profile
	}
	log := s.m.cfg.Log.With("subscription", s.id, "uri", s.data.URI, "event", n.event, "nf", n.id)
	body, err := jsondoc.Encode(m)
	if err != nil {
		log.Error("notification not sent", "err", err)
		return 0, http.StatusInternalServerError, err.Error()
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.m.cfg.Timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.data.URI, bytes.NewReader(body))
	if err != nil {
		log.Error("notification not sent", "err", err)
		return 0, http.StatusBadRequest, err.Error()
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/problem+json")
	r.Header.Set("User-Agent", "NRF-"+s.m.instanceID)                     // TS 29.500 table 5.2.2.2-1
	r.Header.Set("3gpp-Sbi-Callback", "Nnrf_NFManagement_NFStatusNotify") // TS 29.500 §5.2.3.2.3
	a, err := s.m.cfg.Client.Do(r)
	if err != nil {
		if s.ctx.Err() == nil {
			log.Warn("subscriber not reached, trying again", "err", err)
		}
		if u, ok := errors.AsType[*url.Error](err); ok { // without the URI
			err = u.Err
		}
		return 0, again, err.Error()
	}
	defer a.Body.Close()
	_, _ = io.CopyN(io.Discard, a.Body, 64<<10) // so that the connection can be used again
	switch {
	case a.StatusCode < 300:
		log.Debug("notification sent", "status", a.StatusCode)
	case a.StatusCode >= 500 || a.StatusCode == http.StatusTooManyRequests:
		log.Warn("the subscriber has a problem, trying again", "status", a.StatusCode)
		return a.StatusCode, again, ""
	default:
		// Not tried again: it would be refused again. An Open5GS NF answers 403 to news
		// of itself and 404 if it does not know the NF that left.
		log.Info("the subscriber refused a notification", "status", a.StatusCode)
	}
	return a.StatusCode, a.StatusCode, ""
}
