package profile

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func subscription(t testing.TB, attributes string) *Subscription {
	t.Helper()
	s, err := ParseSubscription([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/notify",`+attributes+`}`), 16, []PLMN{{MCC: "001", MNC: "01"}})
	if err != nil {
		t.Fatalf("%s: %v", attributes, err)
	}
	return s
}

func TestSubscriptionRefused(t *testing.T) {
	const missing, mandatory, optional = "MANDATORY_IE_MISSING", "MANDATORY_IE_INCORRECT", "OPTIONAL_IE_INCORRECT"
	for _, tt := range []struct{ body, cause, param string }{
		{`{}`, missing, "/nfStatusNotificationUri"},
		{`{"nfStatusNotificationUri":"ftp://192.0.2.9/"}`, mandatory, "/nfStatusNotificationUri"},
		{`{"nfStatusNotificationUri":"file:///etc/passwd"}`, mandatory, "/nfStatusNotificationUri"},
		{`{"nfStatusNotificationUri":"/notify"}`, mandatory, "/nfStatusNotificationUri"},
		{`{"nfStatusNotificationUri":"http://a@192.0.2.9/"}`, mandatory, "/nfStatusNotificationUri"},
		{`{"nfStatusNotificationUri":"http://192.0.2.9/?a"}`, mandatory, "/nfStatusNotificationUri"}, // TS 29.501 §4.4.3
		{`{"nfStatusNotificationUri":"http://192.0.2.9/#"}`, mandatory, "/nfStatusNotificationUri"},
		{`"subscrCond":{}`, optional, "/subscrCond"},
		{`"subscrCond":null`, optional, "/subscrCond"},                                       // must not read as "all NFs"
		{`"subscrCond":{"nfType":"AMF","serviceName":"namf-comm"}`, optional, "/subscrCond"}, // mutually exclusive
		{`"subscrCond":{"nfInstanceId":"x"}`, "", "/subscrCond/nfInstanceId"},
		{`"subscrCond":{"nfGroupId":"g"}`, "", "/subscrCond/nfType"},
		{`"subscrCond":{"conditionType":"UPF_COND","taiList":[]}`, optional, "/subscrCond"},
		{`"notifCondition":{}`, optional, "/notifCondition"},
		{`"notifCondition":{"monitoredAttributes":["/a"],"unmonitoredAttributes":["/b"]}`, optional, "/notifCondition"},
		{`"notifCondition":{"monitoredAttributes":["a"]}`, optional, "/notifCondition/monitoredAttributes/0"},
		{`"reqNotifEvents":[]`, optional, "/reqNotifEvents"},
		{`"validityTime":"tomorrow"`, optional, "/validityTime"},
		{`"nid":"00000000001"`, optional, "/nid"},
		{`"requesterFeatures":"x"`, optional, "/requesterFeatures"},
	} {
		body := tt.body
		if body[0] != '{' {
			body = `{"nfStatusNotificationUri":"http://192.0.2.9/notify",` + body + `}`
		}
		_, err := ParseSubscription([]byte(body), 16, nil)
		if err == nil {
			t.Errorf("%s: accepted", body)
			continue
		}
		p := problem(t, err)
		if p.Status != 400 || tt.cause != "" && p.Cause != tt.cause || p.InvalidParams[0].Param != tt.param {
			t.Errorf("%s: %v", body, p)
		}
	}
}

// §6.1.6.2.35 to .42, .55, .64, .67, .100, .101 and §6.1.6.2.16.
func TestConditions(t *testing.T) {
	services := func(a string) string { return `"nfServices":[` + service(a) + `]` }
	amf := `"nfType":"AMF","amfInfo":{"amfRegionId":"02","amfSetId":"001","guamiList":[{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"0200AB"}]}`
	const set = "set1.region02.amfset.5gc.mnc001.mcc001"
	for _, tt := range []struct {
		cond, nf string
		want     bool
	}{
		{`{"nfInstanceId":"` + strings.ToUpper(id) + `"}`, ``, true},
		{`{"nfInstanceId":"5947a69a-f61b-4bc1-b9da-47c9c5d14b64"}`, ``, false},
		{`{"nfInstanceIdList":["5947a69a-f61b-4bc1-b9da-47c9c5d14b64","` + id + `"]}`, ``, true},
		{`{"nfType":"SMF"}`, ``, true},
		{`{"nfType":"AMF"}`, ``, false},
		{`{"serviceName":"nsmf-pdusession"}`, services(""), true},
		{`{"serviceName":"nsmf-event"}`, services(""), false},
		{`{"serviceName":"nsmf-pdusession"}`, services(`"allowedNfTypes":["PCF"]`), false}, // not for this subscriber
		{`{"conditionType":"SERVICE_NAME_LIST_COND","serviceNameList":["a","nsmf-pdusession"]}`, services(""), true},
		{`{"amfSetId":"001"}`, amf, true},
		{`{"amfSetId":"001","amfRegionId":"03"}`, amf, false},
		{`{"amfRegionId":"02"}`, amf, true},
		{`{"guamiList":[{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"0200ab"}]}`, amf, true},
		{`{"guamiList":[{"plmnId":{"mcc":"001","mnc":"02"},"amfId":"0200ab"}]}`, amf, false},
		{`{"snssaiList":[{"sst":1},{"sst":2}]}`, `"sNssais":[{"sst":2}]`, true},
		{`{"snssaiList":[{"sst":1}]}`, `"sNssais":[{"sst":1,"sd":"000001"}]`, false},
		{`{"snssaiList":[{"sst":1}]}`, `"sNssais":[{"sst":1,"sd":"FFFFFF"}]`, true}, // TS 23.003 §28.4.2
		{`{"snssaiList":[{"sst":1,"sd":"00000A"}]}`, `"sNssais":[{"sst":1,"sd":"000001","sdRanges":[{"start":"000001","end":"00000a"}]}]`, true},
		{`{"snssaiList":[{"sst":1,"sd":"00000B"}]}`, `"sNssais":[{"sst":1,"sd":"000001","sdRanges":[{"start":"000001","end":"00000a"}]}]`, false},
		{`{"snssaiList":[{"sst":1}]}`, ``, true}, // "can serve any S-NSSAI"
		{`{"snssaiList":[{"sst":1}]}`, `"sNssais":[{"sst":1}],"perPlmnSnssaiList":[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":2}]}]`, false},
		{`{"snssaiList":[{"sst":1}],"nsiList":["n"]}`, `"sNssais":[{"sst":1}]`, false},
		{`{"snssaiList":[{"sst":1}],"nsiList":["n"]}`, `"sNssais":[{"sst":1}],"nsiList":["n"]`, true},
		{`{"nfType":"UDM","nfGroupId":"g"}`, `"nfType":"UDM","udmInfo":{"groupId":"g"}`, true},
		{`{"nfType":"UDM","nfGroupId":"g"}`, `"nfType":"UDM"`, false},
		{`{"conditionType":"NF_GROUP_LIST_COND","nfType":"CHF","nfGroupIdList":["f","g"]}`, `"nfType":"CHF","chfInfoList":{"a":{"groupId":"g"}}`, true},
		{`{"nfSetId":"` + strings.ToUpper(set) + `"}`, `"nfSetIdList":["` + set + `"]`, true},
		{`{"nfSetId":"` + set + `"}`, ``, false},
		{`{"nfServiceSetId":"s1"}`, services(`"nfServiceSetIdList":["S1"]`), true},
		{`{"nfServiceSetId":"s1","nfSetId":"` + set + `"}`, services(`"nfServiceSetIdList":["s1"]`), false},
		{`{"scpDomains":["d"]}`, `"scpDomains":["c","d"]`, true},
		{`{"scpDomains":["d"],"nfTypeList":["AMF"]}`, `"scpDomains":["d"]`, false},
	} {
		s := subscription(t, `"reqNfType":"AMF","subscrCond":`+tt.cond)
		if got := s.Covers(parsed(t, with(tt.nf))); got != tt.want {
			t.Errorf("%s and %s: %v", tt.cond, tt.nf, got)
		}
	}
	for _, tt := range []struct {
		more, nf string
		want     bool
	}{
		{`"plmnId":{"mcc":"001","mnc":"01"}`, `"plmnList":[{"mcc":"001","mnc":"01"}]`, true},
		{`"plmnId":{"mcc":"001","mnc":"02"}`, `"plmnList":[{"mcc":"001","mnc":"01"}]`, false},
		{`"plmnId":{"mcc":"001","mnc":"02"},"subscrCond":{"nfInstanceId":"` + id + `"}`, `"plmnList":[{"mcc":"001","mnc":"01"}]`, true}, // NOTE 7
		{`"plmnId":{"mcc":"001","mnc":"01"},"nid":"0000000000A"`, `"snpnList":[{"mcc":"001","mnc":"01","nid":"0000000000a"}]`, true},
		{`"servingScope":["a","b"]`, `"servingScope":["b"]`, true},
		{`"servingScope":["a"]`, ``, false}, // NOTE 4
		{`"onboardingCapability":true`, ``, false},
		{`"onboardingCapability":true`, `"onboardingCapability":true`, true},
	} {
		if got := subscription(t, tt.more).Covers(parsed(t, with(tt.nf))); got != tt.want {
			t.Errorf("%s and %s: %v", tt.more, tt.nf, got)
		}
	}
	if subscription(t, `"reqNfType":"AMF"`).Covers(nil) {
		t.Error("covers no NF")
	}
}

// The "allowed..." attributes: §6.1.6.2.2, §6.1.6.2.3 with NOTE 5, §6.1.6.2.16
// NOTE 2.
func TestWhoMayKnow(t *testing.T) {
	for _, tt := range []struct {
		requester, nf string
		want          bool
	}{
		{``, ``, true},
		{`"reqNfType":"AMF"`, `"allowedNfTypes":["SMF","AMF"]`, true},
		{`"reqNfType":"PCF"`, `"allowedNfTypes":["SMF","AMF"]`, false},
		{``, `"allowedNfTypes":["AMF"]`, false}, // did not tell its type
		{`"reqNfFqdn":"AMF1.example.org"`, `"allowedNfDomains":["^.*\\.example\\.org$"]`, true},
		{`"reqNfFqdn":"amf1.example.org.evil.net"`, `"allowedNfDomains":[".*\\.example\\.org"]`, false},
		{``, `"allowedNfDomains":[".*"]`, false},
		{``, `"allowedPlmns":[{"mcc":"001","mnc":"01"}]`, true}, // it is in our PLMN
		{`"reqPlmnList":[{"mcc":"999","mnc":"70"}]`, `"allowedPlmns":[{"mcc":"001","mnc":"01"}]`, false},
		{`"reqPlmnList":[{"mcc":"999","mnc":"70"}]`, `"allowedPlmns":[{"mcc":"001","mnc":"01"}],"plmnList":[{"mcc":"999","mnc":"70"}]`, true},
		{`"reqPlmnList":[{"mcc":"999","mnc":"70"}]`, ``, true},
		{`"reqSnpnList":[{"mcc":"001","mnc":"01","nid":"00000000001"}]`, ``, false}, // none is allowed without a list
		{`"reqSnpnList":[{"mcc":"001","mnc":"01","nid":"00000000001"}]`, `"allowedSnpns":[{"mcc":"001","mnc":"01","nid":"00000000001"}]`, true},
		{`"reqSnpnList":[{"mcc":"001","mnc":"01","nid":"00000000001"}]`, `"snpnList":[{"mcc":"001","mnc":"01","nid":"00000000001"}]`, true},
		{`"reqSnssais":[{"sst":1}]`, `"allowedNssais":[{"sst":1},{"sst":2}]`, true},
		{`"reqSnssais":[{"sst":3}]`, `"allowedNssais":[{"sst":1},{"sst":2}]`, false},
		{``, `"allowedNssais":[{"sst":1}]`, false},
		{`"reqPerPlmnSnssais":[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":1}]}]`, `"allowedNssais":[{"sst":1}]`, true},
		// The list of a service prevails.
		{`"reqNfType":"PCF"`, `"allowedNfTypes":["AMF"],"nfServices":[` + service(`"allowedNfTypes":["PCF"]`) + `]`, true},
		{`"reqNfType":"PCF"`, `"allowedNfTypes":["AMF"],"nfServices":[` + service("") + `]`, false},
	} {
		if tt.requester != "" {
			tt.requester += ","
		}
		if got := subscription(t, tt.requester+`"x":1`).Covers(parsed(t, with(tt.nf))); got != tt.want {
			t.Errorf("%s and %s: %v", tt.requester, tt.nf, got)
		}
	}
}

func text0(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestView(t *testing.T) {
	p := parsed(t, with(`"allowedNfTypes":["AMF"],"allowedPlmns":[{"mcc":"001","mnc":"01"}],"allowedNfDomains":[".*"],"allowedNssais":[{"sst":1}],
		"allowedSnpns":[{"mcc":"001","mnc":"01","nid":"00000000001"}],"interPlmnFqdn":"a.example","vendorSpecific-010415":1,
		"nfServices":[`+service(`"serviceInstanceId":"a","allowedNfTypes":["AMF"],"interPlmnFqdn":"b.example"`)+`,`+service(`"serviceInstanceId":"secret","allowedNfTypes":["PCF"]`)+`]`))
	const who = `"reqNfType":"AMF","reqNfFqdn":"amf","reqSnssais":[{"sst":1}]`
	before := string(p.JSON())
	v := text0(t, subscription(t, who).View(p))
	if strings.Contains(v, "allowed") || strings.Contains(v, "interPlmnFqdn") || strings.Contains(v, "secret") || strings.Contains(v, "nfServiceList") ||
		!strings.Contains(v, `"nfServices":[{`) || !strings.Contains(v, "vendorSpecific") {
		t.Error(v)
	}
	v = text0(t, subscription(t, who+`,"requesterFeatures":"5"`).View(p))
	if strings.Contains(v, "allowed") || strings.Count(v, "interPlmnFqdn") != 2 || strings.Contains(v, "secret") || strings.Contains(v, "nfServices") ||
		!strings.Contains(v, `"nfServiceList":{"a":{`) {
		t.Error(v)
	}
	if v = text0(t, Trace(p)); strings.Contains(v, "allowed") || strings.Contains(v, "nfServices") || !strings.Contains(v, id) {
		t.Error(v)
	}
	if string(p.JSON()) != before || text0(t, p.doc) != before {
		t.Error("the profile changed")
	}
}

// §6.1.6.2.43 with its examples, and §6.1.6.2.16 NOTE 5.
func TestChanged(t *testing.T) {
	two := func(a, b string) string {
		return `"nfServices":[` + service(`"serviceInstanceId":"a",`+a) + `,` + service(`"serviceInstanceId":"b",`+b) + `]`
	}
	for _, tt := range []struct {
		cond, old, new string
		want           bool
	}{
		{``, `"priority":1`, `"priority":1`, false},
		{``, `"priority":1`, `"priority":2`, true},
		{``, `"load":1`, `"load":2`, true},
		{``, `"allowedNfTypes":["AMF"]`, `"allowedNfTypes":["AMF","PCF"]`, false}, // §5.2.2.6.2
		{``, `"load":1,"loadTimeStamp":"2026-01-01T00:00:00Z"`, `"load":1,"loadTimeStamp":"2026-01-01T00:00:01Z"`, false},
		{`"unmonitoredAttributes":["/load"]`, `"load":1,"loadTimeStamp":"2026-01-01T00:00:00Z"`, `"load":2,"loadTimeStamp":"2026-01-01T00:00:01Z"`, false},
		{`"unmonitoredAttributes":["/load"]`, `"load":1,"priority":1`, `"load":2,"priority":2`, true},
		{`"monitoredAttributes":["/nfStatus"]`, `"priority":1`, `"priority":2`, false},
		{`"monitoredAttributes":["/nfStatus"]`, ``, `"nfStatus":"SUSPENDED"`, true},
		{`"monitoredAttributes":["/recoveryTime"]`, ``, `"recoveryTime":"2026-01-01T00:00:00Z"`, true},
		{`"monitoredAttributes":["/nfServices/0"]`, two(`"load":1`, `"load":1`), two(`"load":1`, `"load":2`), true},
		{`"monitoredAttributes":["/nfServices/0/priority"]`, two(`"load":1`, `"load":1`), two(`"load":1`, `"load":2`), false},
		{`"unmonitoredAttributes":["/nfServices/0/load"]`, two(`"load":1`, `"load":1`), two(`"load":1`, `"load":2`), false},
		{`"unmonitoredAttributes":["/nfServices/0"]`, two(`"load":1`, `"load":1`), two(`"load":1`, `"priority":2`), false},
	} {
		a := `"reqNfType":"AMF"`
		if tt.cond != "" {
			a += `,"notifCondition":{` + tt.cond + `}`
		}
		for _, f := range []string{"0", "1"} {
			if f == "1" && strings.Contains(tt.cond, "nfServices") {
				continue
			}
			s := subscription(t, a+`,"requesterFeatures":"`+f+`"`)
			if got := s.Changed(s.View(parsed(t, with(tt.old))), s.View(parsed(t, with(tt.new)))); got != tt.want {
				t.Errorf("features %s: %s from %s to %s: %v", f, tt.cond, tt.old, tt.new, got)
			}
		}
	}
}

func TestLoadChange(t *testing.T) {
	for _, tt := range []struct {
		old, new string
		only     bool
		most     int
	}{
		{`"load":1`, `"load":9`, true, 8},
		{`"load":9,"nfServices":[` + service(`"load":50`) + `]`, `"load":9,"nfServices":[` + service(`"load":20`) + `]`, true, 30},
		{`"load":1`, `"load":2,"priority":1`, false, 0},
		{``, `"load":2`, true, 100},
		{`"nfServices":[` + service("") + `]`, `"nfServiceList":{"s":` + service("") + `}`, true, 0}, // the same in another form
	} {
		if only, most := LoadChange(parsed(t, with(tt.old)), parsed(t, with(tt.new))); only != tt.only || most != tt.most {
			t.Errorf("%s to %s: %v %d", tt.old, tt.new, only, most)
		}
	}
}

func TestSubscriptionAnswer(t *testing.T) {
	s := subscription(t, `"reqNfType":"AMF","requesterFeatures":"1","x":[1.0],"validityTime":"2030-01-01T00:00:00Z"`)
	b, err := s.Answer("abc", time.Date(2027, 1, 2, 4, 4, 5, 9, time.FixedZone("", 3600)), "5")
	if want := `{"nfStatusNotificationUri":"http://192.0.2.9/notify","nrfSupportedFeatures":"5","reqNfType":"AMF","subscriptionId":"abc","validityTime":"2027-01-02T03:04:05Z","x":[1.0]}`; err != nil || string(b) != want {
		t.Errorf("%s, %v", b, err)
	}
}

func FuzzSubscription(f *testing.F) {
	for _, s := range []string{`"subscrCond":{"nfType":"SMF"},"reqNfType":"AMF","notifCondition":{"monitoredAttributes":["/nfServices/0/load"]}`,
		`"subscrCond":{"conditionType":"SERVICE_NAME_LIST_COND","serviceNameList":["x"]},"requesterFeatures":"5"`,
		`"subscrCond":{"snssaiList":[{"sst":1,"sd":"000001"}]},"notifCondition":{"unmonitoredAttributes":["/smfInfo/taiList/0"]}`,
		`"subscrCond":{"amfSetId":"001"},"plmnId":{"mcc":"001","mnc":"01"}`} {
		f.Add([]byte(`{"nfStatusNotificationUri":"http://192.0.2.9/notify",` + s + `}`))
	}
	a, b := parsed(f, open5gsSMF), parsed(f, open5gsAMF)
	f.Fuzz(func(t *testing.T, body []byte) {
		s, err := ParseSubscription(body, 16, a.PLMNs)
		if err != nil {
			problem(t, err)
			return
		}
		for _, p := range []*Profile{a, b} {
			covers := s.Covers(p)
			again, err := ParseSubscription(s.JSON(), 16, a.PLMNs)
			if err != nil || again.Covers(p) != covers {
				t.Fatalf("%s is another one when read back: %v", s.JSON(), err)
			}
			v := s.View(p)
			if s.Changed(v, v) {
				t.Fatal("a change between the same")
			}
		}
		s.Changed(s.View(a), s.View(b))
		if _, err := s.Answer("x", time.Unix(0, 0), "5"); err != nil {
			t.Fatal(err)
		}
	})
}
