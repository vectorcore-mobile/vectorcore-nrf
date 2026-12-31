package profile

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

var ours = []PLMN{{MCC: "001", MNC: "01"}}

// q makes a query: "name=value" pairs, whose values are percent-encoded here,
// but for the commas between the elements of a list.
func q(pairs ...string) string {
	var out []string
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		sep := "\x00"
		if !strings.ContainsAny(v, `{["`) {
			sep = ","
		}
		var items []string
		for _, i := range strings.Split(v, sep) {
			items = append(items, url.QueryEscape(i))
		}
		out = append(out, k+"="+strings.Join(items, ","))
	}
	return strings.Join(out, "&")
}

func search(t testing.TB, target string, pairs ...string) *Search {
	t.Helper()
	s, err := ParseSearch(q(append([]string{"target-nf-type=" + target, "requester-nf-type=AMF"}, pairs...)...), ours)
	if err != nil {
		t.Fatalf("%v: %v", pairs, err)
	}
	return s
}

func TestSearchRefused(t *testing.T) {
	const both = "target-nf-type=SMF&requester-nf-type=AMF&"
	const missing, mandatory, optional = "MANDATORY_QUERY_PARAM_MISSING", "MANDATORY_QUERY_PARAM_INCORRECT", "OPTIONAL_QUERY_PARAM_INCORRECT"
	for _, tt := range []struct{ query, cause, param string }{
		{"", missing, "requester-nf-type"},
		{"requester-nf-type=AMF", missing, "target-nf-type"},
		{"target-nf-type=&requester-nf-type=AMF", mandatory, "target-nf-type"},
		{both + "complex-query=x", "INVALID_QUERY_PARAM", "complex-query"},
		{both + "snssais=x", optional, "snssais"},
		{both + "snssais=" + url.QueryEscape(`{"sst":1}`), optional, "snssais"},
		{both + "snssais=" + url.QueryEscape(`[{"sst":256}]`), optional, "snssais"},
		{both + "snssais=[]", optional, "snssais"},
		{both + "dnn=a&dnn=b", optional, "dnn"},
		{both + "dnn=%zz", optional, "dnn"},
		{both + "dnn=", optional, "dnn"},
		{both + "tai=" + url.QueryEscape(`{"plmnId":{"mcc":"001","mnc":"01"}}`), optional, "tai"},
		{both + "limit=0", optional, "limit"},
		{both + "limit=-1", optional, "limit"},
		{both + "limit=99999999999999999999", optional, "limit"},
		{both + "max-payload-size=2001", optional, "max-payload-size"}, // "Maximum: 2000"
		{both + "target-nf-instance-id=x", optional, "target-nf-instance-id"},
		{both + "requester-features=g", optional, "requester-features"},
		{both + "service-names=a,b&required-features=0", optional, "required-features"},
		{both + "service-names=a,,b", optional, "service-names"},
		{both + "service-names=a" + strings.Repeat(",a", 100), optional, "service-names"},
		{both + "exclude-nfservinst-list=" + url.QueryEscape(`[{"serviceInstanceId":"x"}]`), optional, "exclude-nfservinst-list"},
	} {
		_, err := ParseSearch(tt.query, ours)
		if err == nil {
			t.Errorf("%.80s: accepted", tt.query)
			continue
		}
		p := problem(t, err)
		if p.Status != 400 || p.Cause != tt.cause || p.InvalidParams[0].Param != "query: "+tt.param {
			t.Errorf("%.80s: %v", tt.query, p)
		}
	}
	if s, err := ParseSearch(both+"service-names=a"+strings.Repeat(",a", 99), ours); err != nil || len(s.services) != 100 {
		t.Error(err)
	}
}

// "the NRF shall ignore the unsupported query parameters" (§5.3.2.2.2).
func TestSearchIgnores(t *testing.T) {
	s := search(t, "AMF", "x=1", "upf-iwk-eps-ind=true", "supi=imsi-001010000000001", "tai="+tai("000001"))
	if got := strings.Join(s.Ignored, " "); got != "supi upf-iwk-eps-ind x" {
		t.Error(got)
	}
}

func tai(tac string) string { return `{"plmnId":{"mcc":"001","mnc":"01"},"tac":"` + tac + `"}` }

func info(typ, name, body string) string {
	return `"plmnList":[{"mcc":"001","mnc":"01"}],"nfType":"` + typ + `","` + name + `":{` + body + `}`
}

func TestSearchMatches(t *testing.T) {
	const plmn = `"plmnList":[{"mcc":"001","mnc":"01"}]`
	services := func(a ...string) string {
		for i, x := range a {
			a[i] = service(`"serviceInstanceId":"` + string(rune('a'+i)) + `",` + x)
		}
		return plmn + `,"nfServices":[` + strings.Join(a, ",") + `]`
	}
	smf := func(more string, slices ...string) string {
		var l []string
		for _, s := range slices {
			nssai, dnn, _ := strings.Cut(s, " ")
			l = append(l, `{"sNssai":`+nssai+`,"dnnSmfInfoList":[{"dnn":"`+dnn+`"}]}`)
		}
		return `"sNssaiSmfInfoList":[` + strings.Join(l, ",") + `]` + more
	}
	const s1, s2 = `{"sst":1}`, `{"sst":2}`
	guami := func(id string) string { return `{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"` + id + `"}` }
	amf := `"amfRegionId":"02","amfSetId":"0A1","guamiList":[` + guami("0200AB") + `]`
	const set = "set1.smfset.5gc.mnc001.mcc001"
	for _, tt := range []struct {
		target, query, nf string
		why               string // "" is a match
	}{
		{"SMF", "", plmn, ""},
		{"AMF", "", plmn, "target-nf-type"},
		{"SMF", "", `"nfStatus":"SUSPENDED"`, "nfStatus"},
		{"SMF", "", `"nfStatus":"UNDISCOVERABLE"`, "nfStatus"},
		{"SMF", "target-nf-instance-id=" + strings.ToUpper(id), plmn, ""},
		{"SMF", "target-nf-instance-id=5947a69a-f61b-4bc1-b9da-47c9c5d14b64", plmn, "target-nf-instance-id"},
		{"SMF", "exclude-nfinst-list=" + strings.ToUpper(id), plmn, "exclude-nfinst-list"},
		{"SMF", "target-nf-fqdn=SMF.example", `"fqdn":"smf.example"`, ""},
		{"SMF", "target-nf-fqdn=smf.example", plmn, "target-nf-fqdn"},
		{"SMF", `target-plmn-list=[{"mcc":"999","mnc":"70"},{"mcc":"001","mnc":"01"}]`, plmn, ""},
		{"SMF", `target-plmn-list=[{"mcc":"999","mnc":"70"}]`, plmn, "target-plmn-list"},
		{"SMF", `target-snpn={"mcc":"001","mnc":"01","nid":"0000000000A"}`, `"snpnList":[{"mcc":"001","mnc":"01","nid":"0000000000a"}]`, ""},
		{"SMF", `target-snpn={"mcc":"001","mnc":"01","nid":"0000000000A"}`, plmn, "target-snpn"},
		{"SMF", "target-nf-set-id=" + strings.ToUpper(set), `"nfSetIdList":["` + set + `"]`, ""},
		{"SMF", "exclude-nfset-list=" + set, `"nfSetIdList":["` + set + `"]`, "exclude-nfset-list"},
		{"SMF", "nsi-list=a,b", plmn, ""}, // "the NF can serve any NSI"
		{"SMF", "nsi-list=a,b", `"nsiList":["c"]`, "nsi-list"},
		{"SMF", "serving-scope=a,b", `"servingScope":["a","b","c"]`, ""},
		{"SMF", "serving-scope=a,b", `"servingScope":["a"]`, "serving-scope"}, // "all the areas"
		{"SMF", "scp-domain-list=a", plmn, "scp-domain-list"},

		// Services.
		{"SMF", "service-names=x,nsmf-pdusession", services(`"x":1`), ""},
		{"SMF", "service-names=nsmf-event", services(`"x":1`), "service-names"},
		{"SMF", "service-names=nsmf-pdusession", plmn, "service-names"},
		{"SMF", "service-names=nsmf-pdusession", services(`"nfServiceStatus":"SUSPENDED"`), "nfServiceStatus"},
		{"SMF", "", services(`"nfServiceStatus":"SUSPENDED"`), ""},
		{"SMF", "service-names=nsmf-pdusession", services(`"allowedNfTypes":["PCF"]`), "allowedNfTypes"},
		{"SMF", "", services(`"x":1`) + `,"allowedNfTypes":["PCF"]`, "allowedNfTypes"},
		{"SMF", "", services(`"allowedNfTypes":["AMF"]`) + `,"allowedNfTypes":["PCF"]`, ""}, // the service prevails
		{"SMF", "", plmn + `,"allowedNssais":[{"sst":1}]`, "allowedNssais"},                 // NOTE 12: not told
		{"SMF", `requester-snssais=[{"sst":1}]`, plmn + `,"allowedNssais":[{"sst":1}]`, ""},
		{"SMF", `requester-nf-instance-fqdn=a.example`, plmn + `,"allowedNfDomains":[".*\\.example"]`, ""},
		// "shall be ignored" if the requester is of another PLMN.
		{"SMF", `requester-nf-instance-fqdn=a.example&requester-plmn-list=[{"mcc":"999","mnc":"70"}]`, plmn + `,"allowedPlmns":[{"mcc":"999","mnc":"70"}],"allowedNfDomains":[".*\\.example"]`, "allowedNfDomains"},
		{"SMF", `requester-plmn-list=[{"mcc":"999","mnc":"70"}]`, plmn + `,"allowedPlmns":[{"mcc":"999","mnc":"70"}]`, ""},
		{"SMF", "service-names=nsmf-pdusession&supported-features=5", services(`"supportedFeatures":"1f"`), ""},
		{"SMF", "service-names=nsmf-pdusession&supported-features=105", services(`"supportedFeatures":"1f"`), "required-features"},
		{"SMF", "service-names=nsmf-pdusession,b&supported-features=105", services(`"supportedFeatures":"1f"`), ""}, // ignored
		{"SMF", "service-names=b,nsmf-pdusession&required-features=0,2", services(`"supportedFeatures":"1"`), "required-features"},
		{"SMF", "service-names=b,nsmf-pdusession&required-features=2,0", services(`"x":1`), ""},
		{"SMF", "target-nf-service-set-id=S1", services(`"nfServiceSetIdList":["s1"]`), ""},
		{"SMF", "target-nf-service-set-id=s2", services(`"nfServiceSetIdList":["s1"]`), "target-nf-service-set-id"},
		{"SMF", "target-nf-service-set-id=s2", plmn, "target-nf-service-set-id"},
		{"SMF", "service-names=nsmf-pdusession&exclude-nfserviceset-list=s1", services(`"nfServiceSetIdList":["s1"]`), "exclude-nfserviceset-list"},
		{"SMF", `service-names=nsmf-pdusession&exclude-nfservinst-list=[{"serviceInstanceId":"a","nfInstanceId":"` + id + `"}]`, services(`"x":1`), "exclude-nfservinst-list"},
		{"SMF", `service-names=nsmf-pdusession&exclude-nfservinst-list=[{"serviceInstanceId":"a","nfInstanceId":"5947a69a-f61b-4bc1-b9da-47c9c5d14b64"}]`, services(`"x":1`), ""},

		{"SMF", `requester-plmn-list=[{"mcc":"999","mnc":"70"}]`, plmn + `,"allowedPlmns":[{"mcc":"999","mnc":"71"}]`, "allowedPlmns"},
		{"SMF", `requester-snpn-list=[{"mcc":"999","mnc":"70","nid":"00000000001"}]`, plmn, "allowedSnpns"},

		// S-NSSAIs: NOTE 10, §6.1.6.2.2, .3, .12.
		{"PCF", `snssais=[{"sst":1}]`, `"nfType":"PCF"`, ""},
		{"PCF", `snssais=[{"sst":1}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"000001"}]`, "snssais"},
		{"PCF", `snssais=[{"sst":1,"sd":"000001"}]`, `"nfType":"PCF","sNssais":[{"sst":1}]`, "snssais"},
		{"PCF", `snssais=[{"sst":1,"sd":"00000A"}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"00000a"}]`, ""},
		{"PCF", `snssais=[{"sst":1,"sd":"FFFFFF"}]`, `"nfType":"PCF","sNssais":[{"sst":1}]`, ""},
		{"PCF", `snssais=[{"sst":1,"sd":"000005"}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"000001","sdRanges":[{"start":"000001","end":"000005"}]}]`, ""},
		{"PCF", `snssais=[{"sst":1,"sd":"000006"}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"000001","sdRanges":[{"start":"000001","end":"000005"}]}]`, "snssais"},
		{"PCF", `snssais=[{"sst":1,"sd":"000006"}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"000001","wildcardSd":true}]`, ""},
		{"PCF", `snssais=[{"sst":1}]`, `"nfType":"PCF","sNssais":[{"sst":1,"sd":"000001","wildcardSd":true}]`, "snssais"},
		{"PCF", `snssais=[{"sst":1}]`, `"nfType":"PCF","sNssais":[{"sst":1}],"perPlmnSnssaiList":[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":2}]}]`, "snssais"},
		{"PCF", `snssais=[{"sst":2}]`, `"nfType":"PCF","perPlmnSnssaiList":[{"plmnId":{"mcc":"999","mnc":"70"},"sNssaiList":[{"sst":2}]}]`, "snssais"},
		{"PCF", `snssais=[{"sst":2}]&target-plmn-list=[{"mcc":"999","mnc":"70"}]`, `"nfType":"PCF","plmnList":[{"mcc":"999","mnc":"70"}],"perPlmnSnssaiList":[{"plmnId":{"mcc":"999","mnc":"70"},"sNssaiList":[{"sst":2}]}]`, ""},
		{"PCF", `plmn-specific-snssai-list=[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":1}]}]`, `"nfType":"PCF",` + plmn + `,"sNssais":[{"sst":1}]`, ""},
		{"PCF", `plmn-specific-snssai-list=[{"plmnId":{"mcc":"001","mnc":"02"},"sNssaiList":[{"sst":1}]}]`, `"nfType":"PCF",` + plmn + `,"sNssais":[{"sst":1}]`, "plmn-specific-snssai-list"},
		{"SMF", `service-names=nsmf-pdusession&snssais=[{"sst":1}]`, services(`"sNssais":[{"sst":2}]`), "snssais"},

		// SMF: §6.1.6.2.12, and NOTE 8 of §6.2.6.2.3.
		{"SMF", `snssais=[{"sst":1}]&dnn=internet&tai=` + tai("000001") + `&access-type=3GPP_ACCESS`, plmn, ""},
		{"SMF", `snssais=[{"sst":1}]&dnn=Internet`, info("SMF", "smfInfo", smf("", s1+" internet")), ""},
		{"SMF", `snssais=[{"sst":1}]&dnn=internet`, info("SMF", "smfInfo", smf("", s1+" ims", s2+" internet")), "dnn"}, // not in this slice
		{"SMF", `dnn=internet`, info("SMF", "smfInfo", smf("", s1+" ims", s2+" internet")), ""},
		{"SMF", `dnn=x&snssais=[{"sst":1}]`, info("SMF", "smfInfo", smf("", s1+" *")), ""},
		{"SMF", `snssais=[{"sst":3}]`, info("SMF", "smfInfo", smf("", s1+" *")) + `,"sNssais":[{"sst":3}]`, "snssais"}, // the smfInfo prevails
		{"SMF", `snssais=[{"sst":1}]`, info("SMF", "smfInfo", smf("", s1+" *")) + `,"sNssais":[{"sst":3}]`, ""},
		{"SMF", `access-type=NON_3GPP_ACCESS`, info("SMF", "smfInfo", smf(`,"accessType":["3GPP_ACCESS"]`, s1+" *")), "access-type"},
		{"SMF", `access-type=NON_3GPP_ACCESS`, info("SMF", "smfInfo", smf("", s1+" *")), ""},
		{"SMF", "tai=" + tai("00000A"), info("SMF", "smfInfo", smf(`,"taiList":[`+tai("00000a")+`]`, s1+" *")), ""},
		{"SMF", "tai=" + tai("00000B"), info("SMF", "smfInfo", smf(`,"taiList":[`+tai("00000a")+`]`, s1+" *")), "tai"},
		{"SMF", "tai=" + tai("0000ff"), info("SMF", "smfInfo", smf(`,"taiRangeList":[{"plmnId":{"mcc":"001","mnc":"01"},"tacRangeList":[{"start":"000010","end":"0000FF"}]}]`, s1+" *")), ""},
		{"SMF", "tai=" + tai("000100"), info("SMF", "smfInfo", smf(`,"taiRangeList":[{"plmnId":{"mcc":"001","mnc":"01"},"tacRangeList":[{"start":"000010","end":"0000FF"}]}]`, s1+" *")), "tai"},
		{"SMF", "tai=" + tai("54e001"), info("SMF", "smfInfo", smf(`,"taiRangeList":[{"plmnId":{"mcc":"001","mnc":"01"},"tacRangeList":[{"pattern":"^54E[0-9a-fA-F]{3}$"}]}]`, s1+" *")), ""}, // the example of §6.1.6.2.28
		{"SMF", `tai={"plmnId":{"mcc":"999","mnc":"70"},"tac":"000001"}`, info("SMF", "smfInfo", smf("", s1+" *")), "tai"},                                                                    // "any TAI in the serving network"
		{"SMF", `dnn=ims&tai=` + tai("000001"), `"nfType":"SMF","smfInfoList":{"a":{` + smf(`,"taiList":[`+tai("000001")+`]`, s1+" internet") + `},"b":{` + smf(`,"taiList":[`+tai("000002")+`]`, s1+" ims") + `}}`, "tai"},

		// AMF: §6.1.6.2.11.
		{"AMF", "amf-region-id=02&amf-set-id=0a1", info("AMF", "amfInfo", amf), ""},
		{"AMF", "amf-region-id=03", info("AMF", "amfInfo", amf), "amf-region-id"},
		{"AMF", "amf-set-id=0a2", info("AMF", "amfInfo", amf), "amf-set-id"},
		{"AMF", "guami=" + guami("0200ab"), info("AMF", "amfInfo", amf), ""},
		{"AMF", "guami=" + guami("0200ac"), info("AMF", "amfInfo", amf), "guami"},

		// Subscribers: §6.1.6.2.6 to .8, .20.
		{"UDM", "supi=imsi-001010000000001", `"nfType":"UDM",` + plmn, ""},
		{"UDM", "supi=imsi-999700000000001", `"nfType":"UDM",` + plmn, "supi"}, // "managed by the PLMN of the UDM"
		{"UDM", "supi=nai-a@example.org", `"nfType":"UDM",` + plmn, ""},
		{"UDM", "supi=imsi-123456789059999", info("UDM", "udmInfo", `"supiRanges":[{"start":"123456789040000","end":"123456789059999"}]`), ""},
		{"UDM", "supi=imsi-123456789060000", info("UDM", "udmInfo", `"supiRanges":[{"start":"123456789040000","end":"123456789059999"}]`), "supi"},
		{"UDM", "supi=imsi-12345678905", info("UDM", "udmInfo", `"supiRanges":[{"start":"123456789040000","end":"123456789059999"}]`), "supi"},
		{"UDM", "supi=imsi-123456789040001", info("UDM", "udmInfo", `"supiRanges":[{"pattern":"^imsi-12345678904[0-9]{4}$"}]`), ""},
		{"UDM", "supi=imsi-001010000000001", info("UDM", "udmInfo", `"groupId":"g"`), "supi"}, // we have no mapping
		{"UDM", "group-id-list=f,g", info("UDM", "udmInfo", `"groupId":"g"`), ""},
		{"UDM", "group-id-list=f", info("UDM", "udmInfo", `"groupId":"g"`), "group-id-list"},
		{"UDM", "gpsi=msisdn-49170", info("UDM", "udmInfo", `"gpsiRanges":[{"start":"49160","end":"49179"}]`), ""},
		{"UDM", "gpsi=msisdn-49180", info("UDM", "udmInfo", `"gpsiRanges":[{"start":"49160","end":"49179"}]`), "gpsi"},
		{"UDM", "gpsi=msisdn-15", info("UDM", "udmInfo", `"gpsiRanges":[{"start":"1","end":"20"}]`), "gpsi"}, // no number has both lengths
		{"UDM", "supi=imsi-001010000000001", info("UDM", "udmInfo", `"sharedDataIdRanges":[{"pattern":"x"}]`), "supi"},
		{"UDM", "external-group-identity=extgroupid-a@b", info("UDM", "udmInfo", `"externalGroupIdentifiersRanges":[{"pattern":"extgroupid-.@b"}]`), ""},
		{"UDM", "routing-indicator=12", info("UDM", "udmInfo", `"routingIndicators":["012"]`), "routing-indicator"},
		{"AUSF", "routing-indicator=12", info("AUSF", "ausfInfo", `"routingIndicators":["12"]`), ""},
		{"AUSF", "routing-indicator=12", `"nfType":"AUSF"`, ""},
		{"UDM", "supi=imsi-001010000000001&routing-indicator=1", `"nfType":"UDM",` + plmn + `,"udmInfoList":{"a":{"supiRanges":[{"start":"001010000000001","end":"001010000000001"}],"routingIndicators":["2"]},"b":{"supiRanges":[{"start":"001010000000002","end":"001010000000002"}],"routingIndicators":["1"]}}`, "supi"},
		{"UDR", "data-set=POLICY", info("UDR", "udrInfo", `"supportedDataSets":["SUBSCRIPTION"]`), "data-set"},
		{"UDR", "data-set=POLICY", `"nfType":"UDR"`, ""},
		{"PCF", "dnn=internet", info("PCF", "pcfInfo", `"dnnList":["ims"]`), "dnn"},
		{"PCF", "dnn=internet", info("PCF", "pcfInfo", `"groupId":"g"`), ""},
	} {
		s := search(t, tt.target, strings.FieldsFunc(tt.query, func(r rune) bool { return r == '&' })...)
		if len(s.Ignored) > 0 {
			t.Errorf("%s: ignored %v", tt.query, s.Ignored)
		}
		if m, why := s.Match(parsed(t, with(tt.nf)), Serving); why != tt.why || (m == nil) != (why != "") {
			t.Errorf("%s %s\n and %s:\n %q, want %q", tt.target, tt.query, tt.nf, why, tt.why)
		}
	}
}

// NOTE 11 with its four cases.
func TestDNN(t *testing.T) {
	const oi = ".mnc001.mcc001.gprs"
	p := parsed(t, with(`"plmnList":[{"mcc":"001","mnc":"01"}],"snpnList":[{"mcc":"001","mnc":"01","nid":"0000000000a"}]`))
	for _, tt := range []struct {
		query, have string
		want        bool
	}{
		{"a.b" + oi, "A.B" + oi, true},
		{"a.b", "a.b", true},
		{"a.b", "a.b" + oi, true},
		{"a.b" + oi, "a.b", true},
		{"a.b.mnc002.mcc001.gprs", "a.b", false},
		{"a.b.mnc002.mcc001.gprs", "a.b" + oi, false},
		{"a", "b", false},
		{"a", "a.b", false},
		{"a.nid0000000000a" + oi, "a", true},
		{"mnc001.mcc001.gprs", "x", false},
	} {
		if got := matchDNN(tt.query, tt.have, p); got != tt.want {
			t.Errorf("%s and %s: %v", tt.query, tt.have, got)
		}
	}
}

// §6.2.6.2.3, §6.2.6.2.4.
func TestSearchView(t *testing.T) {
	p := parsed(t, with(`"heartBeatTimer":10,"nrfInfo":{},"allowedNfTypes":["AMF"],"fqdn":"in.example","interPlmnFqdn":"out.example","vendorSpecific-010415":1,
		"plmnList":[{"mcc":"001","mnc":"01"}],"sNssais":[{"sst":1},{"sst":2},{"sst":3,"sd":"000001","sdRanges":[{"start":"000001","end":"000009"}]}],
		"perPlmnSnssaiList":[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":1},{"sst":2},{"sst":3,"sd":"000005"}]}],
		"nfServices":[`+service(`"serviceInstanceId":"a","sNssais":[{"sst":1},{"sst":2}],"perPlmnOauth2ReqList":{},"allowedPlmns":[{"mcc":"999","mnc":"70"}],
			"allowedOperationsPerNfType":{"AMF":["x"],"PCF":["secret"]},"allowedOperationsPerNfInstance":{"`+id+`":["y"],"other":["secret"]}`)+`,`+
		service(`"serviceInstanceId":"b","serviceName":"secret"`)+`,`+service(`"serviceInstanceId":"c","serviceName":"secret","allowedNfTypes":["PCF"]`)+`]`))
	before := string(p.JSON())
	view := func(pairs ...string) string {
		m, why := search(t, "SMF", pairs...).Match(p, Serving)
		if m == nil {
			t.Fatal(pairs, why)
		}
		return text0(t, search(t, "SMF", pairs...).View(m))
	}
	names := "service-names=nsmf-pdusession"
	v := view(names, "requester-nf-instance-id="+id, `snssais=[{"sst":1},{"sst":3,"sd":"000005"}]`)
	want := `{"fqdn":"in.example","interPlmnFqdn":"out.example","ipv4Addresses":["192.0.2.1"],"nfInstanceId":"` + id + `",` +
		`"nfServices":[{"allowedOperationsPerNfInstance":{"` + id + `":["y"]},"allowedOperationsPerNfType":{"AMF":["x"]},"nfServiceStatus":"REGISTERED",` +
		`"sNssais":[{"sst":1}],"scheme":"http","serviceInstanceId":"a","serviceName":"nsmf-pdusession","versions":[{"apiFullVersion":"1.0.0","apiVersionInUri":"v1"}]}],` +
		`"nfStatus":"REGISTERED","nfType":"SMF","perPlmnSnssaiList":[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":1},{"sd":"000005","sst":3}]}],` +
		`"plmnList":[{"mcc":"001","mnc":"01"}],"sNssais":[{"sst":1},{"sd":"000005","sst":3}],"vendorSpecific-010415":1}`
	if v != want {
		t.Errorf("got  %s\nwant %s", v, want)
	}
	if v = view(names, "requester-features=20"); !strings.Contains(v, `"nfServiceList":{"a":{`) || strings.Contains(v, "nfServices") || strings.Contains(v, "PerNfInstance") {
		t.Error(v)
	}
	if v = view(names, "requester-features=1f"); !strings.Contains(v, `"nfServices":[`) {
		t.Error(v)
	}
	// NOTE 3: from another PLMN, the FQDN is the one for outside.
	v = view(names, `requester-plmn-list=[{"mcc":"999","mnc":"70"}]`)
	if !strings.Contains(v, `"fqdn":"out.example"`) || strings.Contains(v, "in.example") || strings.Contains(v, "interPlmnFqdn") {
		t.Error(v)
	}
	if v = view(names, `requester-plmn-list=[{"mcc":"001","mnc":"01"}]`); !strings.Contains(v, `"fqdn":"in.example"`) {
		t.Error(v)
	}
	if text0(t, p.doc) != before {
		t.Error("the profile changed")
	}
}

// §6.1.6.2.3: a subscriber sees only the entry for itself, too.
func TestNotifiedOperations(t *testing.T) {
	p := parsed(t, with(`"nfServices":[`+service(`"allowedOperationsPerNfType":{"AMF":["x"],"PCF":["secret"]},
		"allowedOperationsPerNfInstance":{"`+id+`":["y"],"other":["secret"]}`)+`]`))
	for _, r := range []struct {
		Requester
		want []string
	}{
		{Requester{NFType: "AMF", ID: id, PLMNs: ours}, []string{`"allowedOperationsPerNfInstance":{"` + id + `":["y"]}`, `"allowedOperationsPerNfType":{"AMF":["x"]}`}},
		{Requester{PLMNs: ours}, nil},
	} {
		s := &Subscription{Requester: r.Requester}
		v := text0(t, s.View(p))
		if strings.Contains(v, "secret") || strings.Count(v, "allowedOperations") != len(r.want) {
			t.Error(v)
		}
		for _, w := range r.want {
			if !strings.Contains(v, w) {
				t.Errorf("%s not in %s", w, v)
			}
		}
	}
}

// TS 29.501 §5.3.13: only a comma that is not percent-encoded separates.
func TestCommas(t *testing.T) {
	s, err := ParseSearch("target-nf-type=SMF&requester-nf-type=AMF&service-names=a,b%2Cc&nsi-list=a%2Cb,c+d", ours)
	if err != nil || strings.Join(s.services, "|") != "a|b,c" || strings.Join(s.nsis, "|") != "a,b|c d" {
		t.Error(s, err)
	}
}

func TestRefusedAndUnreadable(t *testing.T) {
	p := parsed(t, with(`"allowedNfDomains":["(?=x)y"],"nfServices":[`+service(`"serviceInstanceId":"a"`)+`,`+
		service(`"serviceInstanceId":"b","serviceName":"x","allowedNfDomains":[".*"]`)+`]`))
	s := search(t, "SMF", "requester-nf-instance-fqdn=a.example", "service-names=nsmf-pdusession")
	if got := strings.Join(s.Refused(p), "|"); got != "allowedNfDomains|service-names" {
		t.Error(got)
	}
	if got := p.Unreadable(); len(got) != 1 || got[0] != "(?=x)y" {
		t.Error(got)
	}
}

func FuzzSearch(f *testing.F) {
	for _, s := range []string{q(`snssais=[{"sst":1,"sd":"0000AB"}]`, "dnn=ims", "tai="+tai("000010"), "service-names=nsmf-pdusession"),
		q("requester-features=20", "supi=imsi-001010000000001", "limit=1", `preferred-tai=`+tai("000001")),
		q(`requester-plmn-list=[{"mcc":"999","mnc":"70"}]`, `plmn-specific-snssai-list=[{"plmnId":{"mcc":"001","mnc":"01"},"sNssaiList":[{"sst":1}]}]`),
		q(`guami={"plmnId":{"mcc":"001","mnc":"01"},"amfId":"020040"}`, "amf-set-id=001", "max-payload-size=1")} {
		f.Add("target-nf-type=SMF&requester-nf-type=AMF&" + s)
		f.Add("target-nf-type=AMF&requester-nf-type=SMF&" + s)
	}
	f.Add("target-nf-type=UDM&requester-nf-type=AUSF&supi=nai-a%40b&service-names=nudm-sdm&required-features=0")
	nfs := []*Profile{parsed(f, open5gsSMF), parsed(f, open5gsAMF), parsed(f, hssUDM)}
	for _, x := range infoSearches {
		nfs = append(nfs, parsed(f, of(x.nfType, x.info)))
		for _, query := range append(slices.Clone(x.yes), x.no...) {
			f.Add(q(append(strings.Split(query, "&"), "target-nf-type="+x.nfType, "requester-nf-type=AMF")...))
		}
	}
	f.Fuzz(func(t *testing.T, query string) {
		s, err := ParseSearch(query, ours)
		if err != nil {
			problem(t, err)
			return
		}
		for _, p := range nfs {
			before := string(p.JSON())
			for _, r := range []Role{Serving, BackupFailure, BackupRemoval} {
				m, why := s.Match(p, r)
				if (m == nil) != (why != "") {
					t.Fatal(m, why)
				}
				if m == nil {
					continue
				}
				for i := range s.Preferences {
					s.Fits(&s.Preferences[i], p)
				}
				if p.Type != s.Target || !p.VisibleTo(&s.Requester) || strings.Contains(text0(t, s.View(m)), `"allowedNf`) {
					t.Fatal("must not be returned")
				}
			}
			if text0(t, p.doc) != before {
				t.Fatal("the profile changed")
			}
		}
	})
}

// §6.2.6.2.4 NOTE 11: the requirement for the PLMN of the requester, from the
// list that itself is not in the answer (§6.1.6.2.3, §6.1.6.2.102).
func TestOAuth2Required(t *testing.T) {
	const a, b, c = `{"mcc":"001","mnc":"01"}`, `{"mcc":"999","mnc":"70"}`, `{"mcc":"999","mnc":"71"}`
	const nf = `"allowedPlmns":[` + a + `,` + b + `,` + c + `],"plmnList":[` + a + `],"nfServices":[`
	list := `"perPlmnOauth2ReqList":{"oauth2RequiredPlmnIdList":[` + b + `],"oauth2NotRequiredPlmnIdList":[` + a + `]}`
	for _, tt := range []struct {
		service, plmn string
		want          any // nil: not there
	}{
		{list + `,"oauth2Required":true`, a, false},
		{list + `,"oauth2Required":false`, b, true},
		{list + `,"oauth2Required":true`, c, true}, // "If the requester PLMN ID is not present [...] oauth2Required"
		{list, c, nil},
		{list, "", false}, // without requester-plmn-list it is our PLMN
		{`"oauth2Required":true`, a, true},
	} {
		var q []string
		if tt.plmn != "" {
			q = append(q, "requester-plmn-list=["+tt.plmn+"]")
		}
		s := search(t, "SMF", q...)
		p := parsed(t, with(nf+service(tt.service)+"]"))
		m, why := s.Match(p, Serving)
		if m == nil {
			t.Fatal(why)
		}
		x := s.View(m)["nfServices"].([]any)[0].(map[string]any)
		if x["oauth2Required"] != tt.want || x["perPlmnOauth2ReqList"] != nil {
			t.Errorf("%s from %s: %v", tt.service, tt.plmn, x)
		}
	}
	for _, bad := range []string{`"perPlmnOauth2ReqList":{"oauth2RequiredPlmnIdList":[` + a + `],"oauth2NotRequiredPlmnIdList":[` + a + `]}`,
		`"perPlmnOauth2ReqList":[]`, `"allowedOperationsPerNfType":{"AMF":[]}`, `"allowedOperationsPerNfInstance":["x"]`} {
		if _, err := Parse([]byte(with(nf+service(bad)+"]")), limits); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}
