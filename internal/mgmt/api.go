package mgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"vectorcore-nrf/internal/disc"
	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
	"vectorcore-nrf/internal/subs"
	"vectorcore-nrf/internal/token"
)

// Source is what the management server shows. Every field is required.
type Source struct {
	Version, BuildDate string
	StartedAt          time.Time
	SBI                *sbi.Server
	TLS                *sbi.TLS // nil without TLS
	Store              *store.Store
	Subs               *subs.Manager
	Discovery          *disc.Service
	Tokens             *token.Service
	Events             *logs.Ring[Event]
	Logs               *logs.Ring[logs.Entry]
}

// Health is the answer of /health.
type Health struct {
	Status string `json:"status" enum:"ok"`
}

// Status is the state of the NRF. Counters are totals since start.
type Status struct {
	Version       string             `json:"version"`
	BuildDate     string             `json:"build_date"`
	StartedAt     time.Time          `json:"started_at"`
	InstanceID    string             `json:"instance_id" doc:"NF instance ID of this NRF."`
	SBI           SBIStatus          `json:"sbi"`
	TLS           TLSStatus          `json:"tls"`
	Instances     InstanceStatus     `json:"instances"`
	Discoveries   DiscoveryStatus    `json:"discoveries"`
	Subscriptions SubscriptionStatus `json:"subscriptions"`
	AccessTokens  TokenStatus        `json:"access_tokens"`
}

// TLSStatus is how the service based interface is protected.
type TLSStatus struct {
	Enabled            bool       `json:"enabled"`
	ClientCertificates bool       `json:"client_certificates" doc:"The NFs must show who they are."`
	CertificateExpires *time.Time `json:"certificate_expires,omitempty" doc:"Of our own certificate."`
}

// SBIStatus is the state of the service based interface.
type SBIStatus struct {
	Listen             string `json:"listen"`
	Requests           uint64 `json:"requests" doc:"Requests received."`
	ConnectionsOpen    int64  `json:"connections_open"`
	ConnectionsRefused uint64 `json:"connections_refused" doc:"Connections closed because of sbi.max_connections."`
}

// InstanceStatus counts the NF instances.
type InstanceStatus struct {
	Total        int `json:"total"`
	Registered   int `json:"registered" doc:"With the status REGISTERED: these can be discovered."`
	ProfileBytes int `json:"profile_bytes" doc:"All profiles together, limited by nf_management.max_all_profiles_bytes."`
}

// DiscoveryStatus counts the answers to discoveries.
type DiscoveryStatus struct {
	Found   uint64 `json:"found"`
	Empty   uint64 `json:"empty" doc:"Answers without an NF."`
	Refused uint64 `json:"refused" doc:"Queries with an error."`
}

// SubscriptionStatus is the state of the subscriptions and notifications.
type SubscriptionStatus struct {
	Total     int    `json:"total"`
	Pending   int    `json:"pending" doc:"Changes that wait to be sent."`
	Delivered uint64 `json:"delivered" doc:"Notifications the subscriber took."`
	Refused   uint64 `json:"refused" doc:"Notifications refused, and not tried again as they are."`
	Failed    uint64 `json:"failed" doc:"Attempts without an answer or with 5xx or 429; they are tried again."`
}

// TokenStatus counts the access tokens.
type TokenStatus struct {
	Enabled bool   `json:"enabled" doc:"There is a key in access_tokens.key_file."`
	Issued  uint64 `json:"issued"`
	Refused uint64 `json:"refused" doc:"Requests with an error, or for what the NF may not use."`
}

// TokenKey is the public key of the access tokens.
type TokenKey struct {
	ID        string `json:"id" doc:"The kid in the header of the tokens."`
	Algorithm string `json:"algorithm"`
	PEM       string `json:"pem" doc:"The public key, for the NFs that check the tokens."`
}

// Instance is an NF instance in short.
type Instance struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Status      string    `json:"status" doc:"As other NFs see it: SUSPENDED without heartbeats."`
	Services    []string  `json:"services" doc:"Names of its services."`
	Heartbeat   int       `json:"heartbeat_seconds"`
	LastContact time.Time `json:"last_contact" doc:"Last registration, update or heartbeat."`
	Due         time.Time `json:"due" doc:"When it is suspended, or removed if it is suspended, without a sign of life."`
	SecondsLeft int       `json:"seconds_left" doc:"Until due."`
}

// Instances is a part of the list.
type Instances struct {
	Total     int        `json:"total" doc:"All that match, also those not in this part."`
	Instances []Instance `json:"instances"`
}

// InstanceDetail is one NF instance with its profile.
type InstanceDetail struct {
	Instance
	ETag       string          `json:"etag"`
	Unreadable []string        `json:"unreadable_patterns" doc:"Patterns in allowedNfDomains that cannot be read: they allow nobody."`
	Profile    json.RawMessage `json:"profile" doc:"NFProfile of TS 29.510."`
}

// Subscription is a subscription to NF instances.
type Subscription struct {
	ID          string          `json:"id"`
	URI         string          `json:"uri" doc:"Where the notifications go."`
	Requester   string          `json:"requester" doc:"NF type of the subscriber, or empty if it did not tell."`
	Expires     time.Time       `json:"expires"`
	SecondsLeft int             `json:"seconds_left"`
	Pending     int             `json:"pending" doc:"NFs it is still to be told about."`
	OnlyBasic   bool            `json:"open5gs_fallback" doc:"It refused NF_PROFILE_CHANGED and gets NF_REGISTERED and NF_DEREGISTERED instead."`
	Last        *Delivery       `json:"last_delivery,omitempty" doc:"The last attempt to send, if there was one since the start."`
	Data        json.RawMessage `json:"data" doc:"SubscriptionData of TS 29.510."`
}

// Delivery is the result of sending one notification.
type Delivery struct {
	Time   time.Time `json:"time"`
	Event  string    `json:"event"`
	NF     string    `json:"nf"`
	Status int       `json:"status" doc:"HTTP status of the answer, or 0."`
	Error  string    `json:"error,omitempty" doc:"Why there was no answer."`
}

// Subscriptions is a part of the list.
type Subscriptions struct {
	Total         int            `json:"total"`
	Subscriptions []Subscription `json:"subscriptions"`
}

// Event is something that happened to an NF instance.
type Event struct {
	Time   time.Time `json:"time"`
	Event  string    `json:"event" enum:"registered,status,changed,deregistered,removed" doc:"removed: by the NRF, as there were no heartbeats."`
	NF     string    `json:"nf"`
	Type   string    `json:"type"`
	Status string    `json:"status" doc:"Now, or the last one."`
	Before string    `json:"before,omitempty" doc:"The status before, if it changed."`
}

// NewEvent returns the event to show, or false for a change of only the load,
// which can come with every heartbeat.
func NewEvent(e store.Event) (Event, bool) {
	p := e.New
	if p == nil {
		p = e.Old
	}
	x := Event{Time: time.Now(), NF: p.ID, Type: logs.Clip(p.Type), Status: logs.Clip(p.Status)}
	switch e.Kind {
	case store.Registered:
		x.Event = "registered"
	case store.Deregistered:
		x.Event = "deregistered"
	case store.Expired:
		x.Event = "removed"
	default:
		if e.Old.Status != e.New.Status {
			x.Event, x.Before = "status", logs.Clip(e.Old.Status)
			break
		}
		if only, _ := profile.LoadChange(e.Old, e.New); only {
			return x, false
		}
		x.Event = "changed"
	}
	return x, true
}

// LogLine is a log record.
type LogLine struct {
	Time    time.Time  `json:"time"`
	Level   string     `json:"level"`
	Message string     `json:"message"`
	Fields  []LogField `json:"fields"`
}

// LogField is an attribute of a log record.
type LogField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Explanation tells how a discovery is answered.
type Explanation struct {
	Matching   int          `json:"matching" doc:"NFs that match, also if limit or max-payload-size leave them out."`
	Returned   int          `json:"returned"`
	OtherTypes int          `json:"other_types" doc:"NFs of another type than target-nf-type. They are not listed."`
	Ignored    []string     `json:"ignored_parameters" doc:"Not supported by this NRF, or not for this type of NF."`
	GUAMI      string       `json:"guami_search,omitempty" enum:"serving,backup_failure,backup_removal" doc:"With guami: the AMFs that have it, or the backups because its AMF failed or was removed."`
	Truncated  bool         `json:"truncated" doc:"There are more NFs than are listed."`
	NFs        []Considered `json:"nfs" doc:"First those returned, in the order of the answer."`
}

// Considered is an NF of the type asked for.
type Considered struct {
	ID       string              `json:"id"`
	Status   string              `json:"status"`
	Returned bool                `json:"returned"`
	Reason   string              `json:"reason,omitempty" doc:"The first query parameter or profile attribute because of which it is not returned."`
	Services []ConsideredService `json:"services"`
}

// ConsideredService is a service of such an NF.
type ConsideredService struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Returned bool   `json:"returned"`
	Reason   string `json:"reason,omitempty" doc:"As for the NF; \"nf\" if only the NF as a whole is not returned. For supported-features it is required-features."`
}

// maxExplained bounds the NFs in an explanation.
const maxExplained = 1000

func left(t time.Time) int { return max(0, int(time.Until(t).Seconds())) }

func summary(i store.Instance) Instance {
	p := i.Profile
	x := Instance{ID: p.ID, Type: p.Type, Status: p.Status, Services: []string{}, Heartbeat: p.HeartBeatTimer,
		LastContact: i.Contact, Due: i.Due, SecondsLeft: left(i.Due)}
	for _, s := range p.Services {
		x.Services = append(x.Services, s.Name)
	}
	return x
}

func (s Source) status() Status {
	c := &s.SBI.Counters
	st := Status{Version: s.Version, BuildDate: s.BuildDate, StartedAt: s.StartedAt, InstanceID: s.Subs.InstanceID(),
		SBI: SBIStatus{s.SBI.Addr(), c.Requests.Load(), c.Open.Load(), c.Refused.Load()}}
	for _, i := range s.Store.All() {
		st.Instances.Total++
		if i.Profile.Status == profile.StatusRegistered {
			st.Instances.Registered++
		}
	}
	st.Instances.ProfileBytes = s.Store.Bytes()
	d, n := &s.Discovery.Counters, &s.Subs.Sent
	st.Discoveries = DiscoveryStatus{d.Found.Load(), d.Empty.Load(), d.Refused.Load()}
	st.Subscriptions = SubscriptionStatus{s.Subs.Count(), s.Subs.Pending(), n.Delivered.Load(), n.Refused.Load(), n.Failed.Load()}
	st.AccessTokens = TokenStatus{s.Tokens.Key != nil, s.Tokens.Issued.Load(), s.Tokens.Refused.Load()}
	if s.TLS != nil {
		st.TLS = TLSStatus{true, s.TLS.Verified, &s.TLS.Leaf.NotAfter}
	}
	return st
}

func (s Source) metrics(w io.Writer) {
	st := s.status()
	head := func(name, kind, help string) { fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind) }
	one := func(name, kind, help, labels string, v any) {
		head(name, kind, help)
		fmt.Fprintf(w, "%s%s %v\n", name, labels, v)
	}
	one("nrf_build_info", "gauge", "Build information.", fmt.Sprintf("{version=%q}", st.Version), 1)
	one("nrf_start_time_seconds", "gauge", "Start of the program, Unix time.", "", s.StartedAt.Unix())
	one("nrf_sbi_requests_total", "counter", "Requests received.", "", st.SBI.Requests)
	one("nrf_sbi_connections_open", "gauge", "Open connections.", "", st.SBI.ConnectionsOpen)
	one("nrf_sbi_connections_refused_total", "counter", "Connections over the limit.", "", st.SBI.ConnectionsRefused)

	// The type and status are what an NF says: only known ones become labels.
	count := map[string]int{}
	for _, i := range s.Store.All() {
		typ, status := i.Profile.Type, i.Profile.Status
		if !profile.KnownType(typ) {
			typ = "other"
		}
		if !slices.Contains([]string{profile.StatusRegistered, profile.StatusSuspended, "UNDISCOVERABLE"}, status) {
			status = "other"
		}
		count[fmt.Sprintf("{type=%q,status=%q}", typ, status)]++
	}
	labels := make([]string, 0, len(count))
	for l := range count {
		labels = append(labels, l)
	}
	slices.Sort(labels)
	head("nrf_nf_instances", "gauge", "NF instances by type and status.")
	for _, l := range labels {
		fmt.Fprintf(w, "nrf_nf_instances%s %d\n", l, count[l])
	}
	one("nrf_profile_bytes", "gauge", "Size of all profiles together.", "", st.Instances.ProfileBytes)
	head("nrf_discoveries_total", "counter", "Answers to discoveries.")
	fmt.Fprintf(w, "nrf_discoveries_total{result=\"found\"} %d\nnrf_discoveries_total{result=\"empty\"} %d\nnrf_discoveries_total{result=\"refused\"} %d\n",
		st.Discoveries.Found, st.Discoveries.Empty, st.Discoveries.Refused)
	one("nrf_subscriptions", "gauge", "Subscriptions to NF instances.", "", st.Subscriptions.Total)
	one("nrf_notifications_pending", "gauge", "Changes that wait to be sent.", "", st.Subscriptions.Pending)
	head("nrf_notifications_total", "counter", "Attempts to send a notification.")
	fmt.Fprintf(w, "nrf_notifications_total{result=\"delivered\"} %d\nnrf_notifications_total{result=\"refused\"} %d\nnrf_notifications_total{result=\"failed\"} %d\n",
		st.Subscriptions.Delivered, st.Subscriptions.Refused, st.Subscriptions.Failed)
	head("nrf_access_tokens_total", "counter", "Answers to access token requests.")
	fmt.Fprintf(w, "nrf_access_tokens_total{result=\"issued\"} %d\nnrf_access_tokens_total{result=\"refused\"} %d\n",
		st.AccessTokens.Issued, st.AccessTokens.Refused)
	expires := int64(0)
	if e := st.TLS.CertificateExpires; e != nil {
		expires = e.Unix()
	}
	one("nrf_tls_certificate_expires_seconds", "gauge", "When our certificate ends, in Unix time; 0 without TLS.", "", expires)
}

// Page selects a part of a list. It is exported, as huma sets no defaults in an
// embedded type that is not.
type Page struct {
	Offset int `query:"offset" minimum:"0" default:"0" doc:"How many to leave out at the start."`
	Limit  int `query:"limit" minimum:"1" maximum:"1000" default:"100"`
}

type instanceQuery struct {
	Page
	Type   string `query:"type" doc:"Only this NF type."`
	Status string `query:"status" doc:"Only this status."`
}

func (s Source) instances(q *instanceQuery) Instances {
	x := Instances{Instances: []Instance{}}
	for _, i := range s.Store.All() {
		if q.Type != "" && q.Type != i.Profile.Type || q.Status != "" && q.Status != i.Profile.Status {
			continue
		}
		if x.Total++; x.Total > q.Offset && len(x.Instances) < q.Limit {
			x.Instances = append(x.Instances, summary(i))
		}
	}
	return x
}

func (s Source) subscriptions(q *Page) Subscriptions {
	list, total := s.Subs.List(q.Offset, q.Limit)
	x := Subscriptions{Total: total, Subscriptions: []Subscription{}}
	for _, i := range list {
		y := Subscription{ID: i.ID, URI: i.Data.URI, Requester: i.Data.Requester.NFType, Expires: i.Expires, SecondsLeft: left(i.Expires),
			Pending: i.Pending, OnlyBasic: i.OnlyBasic, Data: i.Data.JSON()}
		if d := i.Last; d != nil {
			y.Last = &Delivery{d.Time, d.Event, d.NF, d.Status, d.Error}
		}
		x.Subscriptions = append(x.Subscriptions, y)
	}
	return x
}

// explainQuery takes the query as it is, to give it to the code of the discovery.
type explainQuery struct{ raw string }

// Resolve is called by huma.
func (q *explainQuery) Resolve(c huma.Context) []error {
	u := c.URL()
	q.raw = u.RawQuery
	return nil
}

func (s Source) explain(query string) (*Explanation, error) {
	e, err := s.Discovery.Explain(query)
	if p := (*sbi.Problem)(nil); errors.As(err, &p) {
		text := []string{strings.TrimSpace(p.Cause + " " + p.Detail)}
		for _, i := range p.InvalidParams {
			text = append(text, i.Param+" "+i.Reason)
		}
		return nil, huma.NewError(p.Status, "an NF would get this error: "+strings.Join(text, "; "))
	} else if err != nil {
		return nil, err
	}
	x := &Explanation{Matching: e.Matching, Returned: e.Returned, OtherTypes: e.OtherTypes, Ignored: e.Query.Ignored, NFs: []Considered{}}
	if x.Ignored == nil {
		x.Ignored = []string{}
	}
	if e.Query.GUAMI != nil {
		x.GUAMI = []string{"serving", "backup_failure", "backup_removal"}[e.Role]
	}
	for _, v := range e.Verdicts {
		if len(x.NFs) == maxExplained {
			x.Truncated = true
			break
		}
		n := Considered{ID: v.Profile.ID, Status: v.Profile.Status, Returned: v.Why == "", Reason: v.Why, Services: []ConsideredService{}}
		for i, why := range v.Services {
			if why == "" && v.Why != "" {
				why = "nf"
			}
			y := v.Profile.Services[i]
			n.Services = append(n.Services, ConsideredService{y.ID, y.Name, why == "", why})
		}
		x.NFs = append(x.NFs, n)
	}
	return x, nil
}

func (s Source) logLines() []LogLine {
	out := []LogLine{}
	for _, e := range s.Logs.Recent() {
		l := LogLine{Time: e.Time, Level: e.Level.String(), Message: e.Message, Fields: []LogField{}}
		for _, f := range e.Fields {
			l.Fields = append(l.Fields, LogField{f.Key, f.Value})
		}
		out = append(out, l)
	}
	return out
}

type answer[T any] struct{ Body T }

func get[Q, T any](api huma.API, path, summary, description string, h func(*Q) (T, error)) {
	id := strings.NewReplacer("/", "-", "{", "", "}", "").Replace("get" + path)
	huma.Register(api, huma.Operation{OperationID: id, Method: http.MethodGet, Path: BasePath + path, Summary: summary, Description: description},
		func(_ context.Context, q *Q) (*answer[T], error) {
			v, err := h(q)
			if err != nil {
				return nil, err
			}
			return &answer[T]{v}, nil
		})
}

func (s Source) register(api huma.API) {
	type none struct{}
	get(api, "/health", "Is the program running", "", func(*none) (Health, error) { return Health{"ok"}, nil })
	get(api, "/status", "State and counters", "", func(*none) (Status, error) { return s.status(), nil })
	get(api, "/instances", "NF instances", "In the order of their IDs.", func(q *instanceQuery) (Instances, error) { return s.instances(q), nil })
	get(api, "/instances/{id}", "One NF instance with its profile", "", func(q *struct {
		ID string `path:"id"`
	}) (InstanceDetail, error) {
		i, ok := s.Store.Get(q.ID)
		if !ok {
			return InstanceDetail{}, huma.Error404NotFound("no such NF instance")
		}
		d := InstanceDetail{summary(i), i.ETag, i.Profile.Unreadable(), i.Profile.JSON()}
		if d.Unreadable == nil {
			d.Unreadable = []string{}
		}
		return d, nil
	})
	get(api, "/subscriptions", "Subscriptions to NF instances", "In the order of their IDs.",
		func(q *Page) (Subscriptions, error) { return s.subscriptions(q), nil })
	get(api, "/discovery/explain", "Why a discovery finds an NF or not",
		"Takes the query of a discovery as an NF sends it (GET /nnrf-disc/v1/nf-instances, TS 29.510 table 6.2.3.2.3.1-1), such as "+
			"target-nf-type=SMF&requester-nf-type=AMF&dnn=internet, and answers it with the same code. Nothing is sent or counted.",
		func(q *explainQuery) (*Explanation, error) { return s.explain(q.raw) })
	get(api, "/token-key", "Public key of the access tokens", "For the NFs that check them. 404 if there are no access tokens.",
		func(*none) (TokenKey, error) {
			k := s.Tokens.Key
			if k == nil {
				return TokenKey{}, huma.Error404NotFound("access_tokens.key_file is not set")
			}
			return TokenKey{k.ID, token.Algorithm, k.Public}, nil
		})
	get(api, "/events", "What happened to NF instances", "The last management.recent_events, oldest first. Changes of only the load are left out.",
		func(*none) ([]Event, error) { return s.Events.Recent(), nil })
	get(api, "/logs", "Recent log records", "The last log.recent, oldest first.", func(*none) ([]LogLine, error) { return s.logLines(), nil })
}
