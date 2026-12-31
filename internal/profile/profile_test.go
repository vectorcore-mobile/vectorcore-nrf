package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"vectorcore-nrf/internal/sbi"
)

var limits = Limits{MaxBytes: 64 << 10, MaxDepth: 16, MaxServices: 10, MaxPatchOps: 20}

const id = "4947a69a-f61b-4bc1-b9da-47c9c5d14b64" // the example of §5.2.2.2.2

// An SMF as Open5GS 157f611 builds it (lib/sbi/nnrf-build.c,
// ogs_nnrf_nfm_build_nf_profile, build_nf_service and build_smf_info). Written
// after its source, not captured.
const open5gsSMF = `{"nfInstanceId":"` + id + `","nfType":"SMF","nfStatus":"REGISTERED","heartBeatTimer":10,
"plmnList":[{"mcc":"001","mnc":"01"}],"ipv4Addresses":["192.0.2.4"],"allowedNfTypes":["AMF"],"priority":0,"capacity":100,"load":0,
"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"internet"}]},
{"sNssai":{"sst":1,"sd":"0000AB"},"dnnSmfInfoList":[{"dnn":"ims"}]}],
"taiList":[{"plmnId":{"mcc":"001","mnc":"01"},"tac":"00000a"}],
"taiRangeList":[{"plmnId":{"mcc":"001","mnc":"01"},"tacRangeList":[{"start":"000010","end":"0000ff"}]}]},
"nfServiceList":{"a1":{"serviceInstanceId":"a1","serviceName":"nsmf-pdusession","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}],
"scheme":"http","nfServiceStatus":"REGISTERED","ipEndPoints":[{"ipv4Address":"192.0.2.4","port":7777}],"allowedNfTypes":["AMF"],
"priority":0,"capacity":100,"load":0}},"nfProfileChangesSupportInd":true}`

const open5gsAMF = `{"nfInstanceId":"` + id + `","nfType":"AMF","nfStatus":"REGISTERED","ipv4Addresses":["192.0.2.5"],
"amfInfo":{"amfSetId":"001","amfRegionId":"02","guamiList":[{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"020040"}],
"taiList":[{"plmnId":{"mcc":"001","mnc":"01"},"tac":"000001"}]}}`

// A UDM as vectorcore-hss 36afbe5 builds it (internal/udm/nrf.go).
const hssUDM = `{"nfInstanceId":"` + id + `","nfInstanceName":"vectorcore-udm","nfType":"UDM","nfStatus":"REGISTERED",
"plmnList":[{"mcc":"001","mnc":"01"}],"ipv4Addresses":["192.0.2.6"],"allowedNfTypes":["AUSF","AMF","SMF","PCF","NEF"],
"nfServices":[{"serviceInstanceId":"nudm-sdm","serviceName":"nudm-sdm","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"},
{"apiVersionInUri":"v2","apiFullVersion":"2.0.0"}],"scheme":"http","nfServiceStatus":"REGISTERED","ipEndPoints":[{"ipv4Address":"192.0.2.6","port":7777}]}]}`

func parsed(t testing.TB, s string) *Profile {
	t.Helper()
	p, err := Parse([]byte(s), limits)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// with returns the smallest profile with more attributes, which can also
// replace those it has.
func with(attributes string) string {
	m := map[string]json.RawMessage{"nfInstanceId": json.RawMessage(`"` + id + `"`), "nfType": json.RawMessage(`"SMF"`),
		"nfStatus": json.RawMessage(`"REGISTERED"`), "ipv4Addresses": json.RawMessage(`["192.0.2.1"]`)}
	if err := json.Unmarshal([]byte("{"+attributes+"}"), &m); err != nil {
		panic(attributes + ": " + err.Error())
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func service(attributes string) string {
	m := map[string]json.RawMessage{"serviceInstanceId": json.RawMessage(`"s"`), "serviceName": json.RawMessage(`"nsmf-pdusession"`),
		"scheme": json.RawMessage(`"http"`), "nfServiceStatus": json.RawMessage(`"REGISTERED"`),
		"versions": json.RawMessage(`[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]`)}
	if err := json.Unmarshal([]byte("{"+attributes+"}"), &m); err != nil {
		panic(attributes + ": " + err.Error())
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestKnownNFs(t *testing.T) {
	smf := parsed(t, open5gsSMF)
	if smf.ID != id || smf.Type != "SMF" || smf.HeartBeatTimer != 10 || !smf.WantsChanges || *smf.Rating.Load != 0 || *smf.Rating.Capacity != 100 {
		t.Errorf("%+v", smf.fields)
	}
	plmn := PLMN{MCC: "001", MNC: "01"}
	want := SMFInfo{
		Slices: []Slice{{SNSSAI: SNSSAI{SST: 1}, DNNs: []DNN{{Name: "internet"}}}, {SNSSAI: SNSSAI{SST: 1, SD: "0000ab"}, DNNs: []DNN{{Name: "ims"}}}},
		Area:   Area{[]TAI{{plmn, "00000a"}}, []TAIRange{{plmn, []Range{{Start: "000010", End: "0000ff"}}}}},
	}
	if len(smf.SMF) != 1 || !reflect.DeepEqual(smf.SMF[0], want) {
		t.Errorf("%+v", smf.SMF)
	}
	if len(smf.Services) != 1 || smf.Services[0].ID != "a1" || smf.Services[0].EndPoints[0].Port != 7777 {
		t.Errorf("%+v", smf.Services)
	}
	amf := parsed(t, open5gsAMF)
	if len(amf.AMF) != 1 || amf.AMF[0].GUAMIs[0] != (GUAMI{plmn, "020040"}) || amf.AMF[0].SetID != "001" || amf.Rating.Priority != nil {
		t.Errorf("%+v", amf.AMF)
	}
	udm := parsed(t, hssUDM)
	if len(udm.Services) != 1 || !reflect.DeepEqual(udm.Services[0].Versions, []string{"v1", "v2"}) || udm.WantsChanges {
		t.Errorf("%+v", udm.Services)
	}
}

func problem(t *testing.T, err error) *sbi.Problem {
	t.Helper()
	var p *sbi.Problem
	if !errors.As(err, &p) {
		t.Fatalf("not a problem: %v", err)
	}
	return p
}

// Causes: TS 29.500 table 5.2.7.2-1. The parameter is a JSON Pointer.
func TestRefused(t *testing.T) {
	const missing, mandatory, optional = "MANDATORY_IE_MISSING", "MANDATORY_IE_INCORRECT", "OPTIONAL_IE_INCORRECT"
	srv := func(a string) string { return `"nfServices":[` + service(a) + `]` }
	smf := func(a string) string {
		return `"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"internet"}]}]` + a + `}`
	}
	for _, tt := range []struct{ attributes, cause, param string }{
		{`"nfInstanceId":"4947a69a-f61b-1bc1-b9da-47c9c5d14b64"`, mandatory, "/nfInstanceId"}, // version 1
		{`"nfInstanceId":"smf-1"`, mandatory, "/nfInstanceId"},
		{`"nfInstanceId":null`, mandatory, "/nfInstanceId"},
		{`"nfType":""`, mandatory, "/nfType"},
		{`"nfStatus":1`, mandatory, "/nfStatus"},
		{`"heartBeatTimer":0`, optional, "/heartBeatTimer"},
		{`"heartBeatTimer":1.5`, optional, "/heartBeatTimer"},
		{`"heartBeatTimer":"10"`, optional, "/heartBeatTimer"},
		{`"load":101`, optional, "/load"},
		{`"load":-1`, optional, "/load"},
		{`"priority":65536`, optional, "/priority"},
		{`"capacity":1e400`, optional, "/capacity"},
		{`"plmnList":[]`, optional, "/plmnList"}, // cardinality 1..N
		{`"plmnList":[{"mcc":"001"}]`, missing, "/plmnList/0/mnc"},
		{`"plmnList":[{"mcc":"001","mnc":"01"},{"mcc":"1","mnc":"01"}]`, mandatory, "/plmnList/1/mcc"},
		{`"snpnList":[{"mcc":"001","mnc":"01"}]`, missing, "/snpnList/0/nid"},
		{`"ipv4Addresses":["192.0.2.256"]`, optional, "/ipv4Addresses/0"},
		{`"ipv4Addresses":["2001:db8::1"]`, optional, "/ipv4Addresses/0"},
		{`"ipv6Addresses":["::ffff:192.0.2.1"]`, optional, "/ipv6Addresses/0"}, // mixed notation
		{`"ipv6Addresses":["2001:db8::1%eth0"]`, optional, "/ipv6Addresses/0"},
		{`"fqdn":"a b.example"`, optional, "/fqdn"},
		{`"sNssais":[{"sst":256}]`, mandatory, "/sNssais/0/sst"},
		{`"sNssais":[{"sst":1,"sd":"1"}]`, optional, "/sNssais/0/sd"},
		{`"sNssais":[{"sst":1,"sd":"000001","wildcardSd":true,"sdRanges":[{"start":"000001","end":"000002"}]}]`, optional, "/sNssais/0"},
		{`"sNssais":[{"sst":1,"wildcardSd":true}]`, optional, "/sNssais/0"},
		{`"allowedNfTypes":"AMF"`, optional, "/allowedNfTypes"},
		{`"allowedPlmns":null`, optional, "/allowedPlmns"}, // must not read as "no restriction"
		{`"recoveryTime":"yesterday"`, optional, "/recoveryTime"},
		{`"ausfInfoList":{"` + strings.Repeat("k", 33) + `":{}}`, optional, "/ausfInfoList"},
		{`"ausfInfoList":{}`, optional, "/ausfInfoList"},
		{`"ausfInfoList":{"a/b~c":{"routingIndicators":["12345"]}}`, optional, "/ausfInfoList/a~1b~0c/routingIndicators/0"},
		{`"udmInfo":{"supiRanges":[{"start":"001010000000001"}]}`, optional, "/udmInfo/supiRanges/0"},
		{`"udmInfo":{"supiRanges":[{"start":"1","end":"2","pattern":"^imsi-1$"}]}`, optional, "/udmInfo/supiRanges/0"},
		{`"udmInfo":{"supiRanges":[{}]}`, optional, "/udmInfo/supiRanges/0"},
		{`"udmInfo":{"supiRanges":[{"start":"2","end":"1"}]}`, optional, "/udmInfo/supiRanges/0"},
		{`"smfInfo":{}`, missing, "/smfInfo/sNssaiSmfInfoList"},
		{smf(`,"taiList":[{"plmnId":{"mcc":"001","mnc":"01"},"tac":"xyz"}]`), mandatory, "/smfInfo/taiList/0/tac"},
		{smf(`,"priority":-1`), optional, "/smfInfo/priority"},
		{`"amfInfo":{"amfRegionId":"02","amfSetId":"400","guamiList":[{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"020040"}]}`, mandatory, "/amfInfo/amfSetId"},
		{srv(`"versions":[]`), mandatory, "/nfServices/0/versions"}, // Open5GS NFs refuse such a profile
		{srv(`"versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"},{"apiVersionInUri":"v1","apiFullVersion":"1.1.0"}]`), mandatory, "/nfServices/0/versions"},
		{srv(`"versions":[{"apiVersionInUri":"v1"}]`), missing, "/nfServices/0/versions/0/apiFullVersion"},
		{srv(`"ipEndPoints":[{"ipv4Address":"192.0.2.1","ipv6Address":"2001:db8::1"}]`), optional, "/nfServices/0/ipEndPoints/0"},
		{srv(`"ipEndPoints":[{"port":65536}]`), optional, "/nfServices/0/ipEndPoints/0/port"},
		{srv(`"scheme":"https"`), missing, "/fqdn"}, // §6.1.6.2.3 NOTE 8
		{`"nfServices":[` + service("") + `,` + service("") + `]`, optional, "/nfServices"},
		{`"nfServiceList":{"other":` + service("") + `}`, optional, "/nfServiceList/other"},
		{`"nfServiceList":[` + service("") + `]`, optional, "/nfServiceList"},
	} {
		_, err := Parse([]byte(with(tt.attributes)), limits)
		if err == nil {
			t.Errorf("%s: accepted", tt.attributes)
			continue
		}
		p := problem(t, err)
		if p.Status != 400 || p.Cause != tt.cause || len(p.InvalidParams) == 0 || p.InvalidParams[0].Param != tt.param {
			t.Errorf("%s: %v", tt.attributes, p)
		}
	}
	for _, s := range []string{``, `[]`, `1`, `null`, `{"a":1,"a":2}`, `{"nfType":`} {
		if _, err := Parse([]byte(s), limits); err == nil || problem(t, err).Cause != "INVALID_MSG_FORMAT" {
			t.Errorf("%q: %v", s, err)
		}
	}
	// A mandatory attribute, or every address, left out.
	for _, name := range []string{"nfInstanceId", "nfType", "nfStatus", "ipv4Addresses"} {
		var m map[string]any
		_ = json.Unmarshal([]byte(with("")), &m)
		delete(m, name)
		b, _ := json.Marshal(m)
		if _, err := Parse(b, limits); err == nil || problem(t, err).Cause != missing {
			t.Errorf("without %s: %v", name, err)
		}
	}
	// JSON names are exact: this is an unknown attribute, not nfType.
	if p := parsed(t, with(`"NFTYPE":"AMF","NfStatus":7`)); p.Type != "SMF" {
		t.Error("read another attribute as nfType")
	}
}

func TestAccepted(t *testing.T) {
	for _, a := range []string{
		`"nfType":"CUSTOM_X","customInfo":{"a":1}`, // §5.2.2.2.2
		`"nfStatus":"UNDISCOVERABLE"`,
		`"load":100,"priority":65535,"capacity":0,"heartBeatTimer":1.0`,
		`"fqdn":"amf"`, `"fqdn":"smf.5gc.mnc001.mcc001.3gppnetwork.org"`,
		`"udmInfo":{"supiRanges":[{"start":"123456789040000","end":"123456789059999"}]}`, // §6.1.6.2.9 examples
		`"udmInfo":{"supiRanges":[{"pattern":"^imsi-12345678904[0-9]{4}$"},{"pattern":"^nai-smartmeter-.+@company\\.com$"}]}`,
		`"sNssais":[{"sst":1,"sd":"000001","wildcardSd":true},{"sst":2,"sd":"000001","sdRanges":[{"start":"000001","end":"0000FF"}]}]`,
		`"ausfInfoList":{"` + strings.Repeat("é", 32) + `":{}}`,
		`"nfServices":[` + service(`"scheme":"https","fqdn":"smf.example.org"`) + `]`,
		`"nfServices":[` + service(`"ipEndPoints":[{"port":0},{"ipv6Address":"2001:db8::1"}]`) + `]`,
		`"nfProfileChangesInd":true`,
	} {
		if _, err := Parse([]byte(with(a)), limits); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
}

// §5.2.2.2.2: attributes of an unknown type are stored; TS 29.500 §6.6.3 has the
// name of vendor-specific ones.
func TestUnknownAttributesStay(t *testing.T) {
	const unknown = `"vendorSpecific-010415":{"a":[1.50,null,{"b":"<é>"}],"big":12345678901234567890},"future":null`
	p := parsed(t, strings.Replace(open5gsSMF, `"nfType"`, unknown+`,"nfType"`, 1))
	p, err := p.Patch([]byte(`[{"op":"replace","path":"/load","value":5}]`), limits)
	if err != nil {
		t.Fatal(err)
	}
	for _, serviceMap := range []bool{true, false} {
		b, err := p.Render(serviceMap)
		if err != nil || !strings.Contains(string(b), unknown[:len(unknown)-len(`,"future":null`)]) || !strings.Contains(string(b), `"future":null`) {
			t.Errorf("%s, %v", b, err)
		}
	}
}

// §6.1.6.2.2: neither indicator is in an answer.
func TestChangesIndicatorsAreNotStored(t *testing.T) {
	p := parsed(t, with(`"nfProfileChangesSupportInd":true,"nfProfileChangesInd":true`))
	if !p.WantsChanges || strings.Contains(string(p.JSON()), "nfProfileChanges") {
		t.Errorf("%v %s", p.WantsChanges, p.JSON())
	}
}

// §6.1.6.2.2 NOTE 15.
func TestRender(t *testing.T) {
	for _, s := range []string{open5gsSMF, hssUDM} {
		p := parsed(t, s)
		for _, serviceMap := range []bool{true, false} {
			b, err := p.Render(serviceMap)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				NFServices    []struct{ ServiceInstanceID string }
				NFServiceList map[string]struct{ ServiceInstanceID string }
			}
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			service := p.Services[0].ID
			if serviceMap && (got.NFServices != nil || got.NFServiceList[service].ServiceInstanceID != service) ||
				!serviceMap && (got.NFServiceList != nil || len(got.NFServices) != 1 || got.NFServices[0].ServiceInstanceID != service) {
				t.Errorf("service map %v: %s", serviceMap, b)
			}
			if again := parsed(t, string(b)); !reflect.DeepEqual(again.fields, p.fields) {
				t.Errorf("read back: %+v", again.fields)
			}
		}
	}
	// An NF may send both forms: nfServiceList counts, and no service is twice.
	p := parsed(t, with(`"nfServiceList":{"s":`+service(`"load":1`)+`},"nfServices":[`+service(`"load":2`)+`,`+service(`"serviceInstanceId":"t"`)+`]`))
	if len(p.Services) != 2 || *p.Services[0].Rating.Load != 1 || p.Services[1].ID != "t" {
		t.Errorf("%+v", p.Services)
	}
}

func TestPatch(t *testing.T) {
	p := parsed(t, open5gsSMF)
	before := string(p.JSON())
	// The heartbeat of §5.2.2.3.2, as Open5GS sends it.
	same, err := p.Patch([]byte(`[{"op":"replace","path":"/nfStatus","value":"REGISTERED"},{"op":"replace","path":"/load","value":0}]`), limits)
	if err != nil || string(same.JSON()) != before {
		t.Errorf("heartbeat: %v", err)
	}
	n, err := p.Patch([]byte(`[{"op":"replace","path":"/nfStatus","value":"UNDISCOVERABLE"},{"op":"replace","path":"/nfServiceList/a1/load","value":50},
		{"op":"add","path":"/smfInfo/sNssaiSmfInfoList/0/dnnSmfInfoList/-","value":{"dnn":"mms"}}]`), limits)
	if err != nil || n.Status != "UNDISCOVERABLE" || *n.Services[0].Rating.Load != 50 || len(n.SMF[0].Slices[0].DNNs) != 2 {
		t.Errorf("%+v, %v", n, err)
	}
	for _, tt := range []struct {
		patch         string
		status        int
		cause, param0 string
	}{
		{`{}`, 400, "INVALID_MSG_FORMAT", ""},
		{`[]`, 400, "INVALID_MSG_FORMAT", ""},
		{`[{"op":"replace","path":"/locality","value":"x"}]`, 409, "", "/locality"}, // "to change value of a non-existing IE"
		{`[{"op":"test","path":"/load","value":1}]`, 409, "", "/load"},
		{`[{"op":"replace","path":"/load","value":5},{"op":"replace","path":"/load","value":500}]`, 400, "OPTIONAL_IE_INCORRECT", "/load"},
		{`[{"op":"remove","path":"/nfType"}]`, 400, "MANDATORY_IE_MISSING", "/nfType"},
		{`[{"op":"remove","path":"/ipv4Addresses"}]`, 400, "MANDATORY_IE_MISSING", "/fqdn"},
		{`[{"op":"replace","path":"/nfServiceList/a1/versions","value":[]}]`, 400, "MANDATORY_IE_INCORRECT", "/nfServiceList/a1/versions"},
		{`[{"op":"replace","path":"/nfInstanceId","value":"5947a69a-f61b-4bc1-b9da-47c9c5d14b64"}]`, 403, "MODIFICATION_NOT_ALLOWED", "/nfInstanceId"},
		{`[{"op":"replace","path":"","value":[]}]`, 400, "INVALID_MSG_FORMAT", ""},
	} {
		_, err := p.Patch([]byte(tt.patch), limits)
		if err == nil {
			t.Errorf("%s: accepted", tt.patch)
			continue
		}
		got := problem(t, err)
		param := ""
		if len(got.InvalidParams) > 0 {
			param = got.InvalidParams[0].Param
		}
		if got.Status != tt.status || got.Cause != tt.cause || param != tt.param0 {
			t.Errorf("%s: %v", tt.patch, got)
		}
	}
	if string(p.JSON()) != before || !reflect.DeepEqual(p.fields, parsed(t, open5gsSMF).fields) {
		t.Error("the profile changed")
	}
}

func TestLimits(t *testing.T) {
	status := func(s string, l Limits) int {
		if _, err := Parse([]byte(s), l); err != nil {
			return problem(t, err).Status
		}
		return 200
	}
	l := limits
	l.MaxBytes = len(open5gsSMF)
	if status(open5gsSMF, l) != 200 || status(open5gsSMF+" ", l) != 413 {
		t.Error("MaxBytes")
	}
	services := func(n int, list bool) string {
		var a, m []string
		for i := range n {
			s := service(fmt.Sprintf(`"serviceInstanceId":"s%d"`, i))
			a, m = append(a, s), append(m, fmt.Sprintf(`"s%d":%s`, i, s))
		}
		if list {
			return with(`"nfServiceList":{` + strings.Join(m, ",") + `}`)
		}
		return with(`"nfServices":[` + strings.Join(a, ",") + `]`)
	}
	for _, list := range []bool{true, false} {
		if status(services(10, list), limits) != 200 || status(services(11, list), limits) != 413 {
			t.Error("MaxServices")
		}
	}
	nested := func(n int) string { // inside the profile, so n+1 in all
		return with(`"x":` + strings.Repeat("[", n) + strings.Repeat("]", n))
	}
	if status(nested(15), limits) != 200 || status(nested(16), limits) != 400 {
		t.Error("MaxDepth")
	}
	// A patch cannot grow a profile over the limit either.
	p := parsed(t, with(""))
	big := func(n int) error {
		_, err := p.Patch([]byte(`[{"op":"add","path":"/x","value":"`+strings.Repeat("x", n)+`"}]`), limits)
		return err
	}
	room := limits.MaxBytes - len(p.JSON()) - len(`,"x":""`)
	if err := big(room); err != nil {
		t.Error("patch at the limit:", err)
	}
	if err := big(room + 1); err == nil || problem(t, err).Status != 413 {
		t.Error("patch over the limit:", err)
	}
}

func TestPattern(t *testing.T) {
	read := func(expr string) Pattern {
		return parsed(t, with(`"allowedNfDomains":[`+string(must(json.Marshal(expr)))+`]`)).Allowed.NFDomains[0]
	}
	for _, tt := range []struct {
		expr, value string
		want        bool
	}{
		{`^imsi-12345678904[0-9]{4}$`, "imsi-123456789041234", true},
		{`^imsi-12345678904[0-9]{4}$`, "imsi-1234567890412345", false},
		{`imsi-1`, "imsi-12", false}, // the whole string must match
		{`a|b`, "ab", false},
		{`a|b`, "b", true},
		{`a)|(b`, "b", false},      // not valid
		{`(?=a)a`, "a", false},     // ECMA-262 look-ahead: not known to Go
		{`(a)\1`, "aa", false},     // back-reference
		{`[`, "[", false},          // not valid
		{`.*`, "a\nb", false},      // in both dialects . is not a line end
		{`5gc\.x`, "5gc.x", true},  // an escaped dot
		{`5gc\.x`, "5gc-x", false}, // is only a dot
	} {
		if got := read(tt.expr).Match(tt.value); got != tt.want {
			t.Errorf("%q on %q: %v", tt.expr, tt.value, got)
		}
	}
	// 19 times a thousand instructions fit, 21 times not.
	many := func(n int) error {
		_, err := Parse([]byte(with(`"allowedNfDomains":["a{1000}"`+strings.Repeat(`,"a{1000}"`, n-1)+`]`)), limits)
		return err
	}
	if err := many(19); err != nil {
		t.Error(err)
	}
	if err := many(21); err == nil || problem(t, err).Cause != "OPTIONAL_IE_INCORRECT" {
		t.Error("too many large patterns:", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestManyErrors(t *testing.T) {
	_, err := Parse([]byte(with(`"ipv4Addresses":[`+strings.TrimSuffix(strings.Repeat("1,", 1000), ",")+`]`)), limits)
	if n := len(problem(t, err).InvalidParams); n != maxParams {
		t.Errorf("%d parameters listed", n)
	}
}

func seeds(f *testing.F, add func(string)) {
	for _, s := range []string{open5gsSMF, open5gsAMF, hssUDM, with(`"udmInfoList":{"a":{"supiRanges":[{"pattern":"^x$"}]}},"vendorSpecific-010415":[1e5,null]`),
		with(`"nfServiceList":{"s":` + service("") + `},"nfServices":[` + service("") + `]`)} {
		add(s)
	}
}

// same checks that a profile can be read back the same, in every form.
func same(t *testing.T, p *Profile) {
	l := limits
	l.MaxBytes *= 8 // the text we write can be longer, by escapes
	b, err := Parse(p.JSON(), l)
	if err != nil || string(b.JSON()) != string(p.JSON()) {
		t.Fatalf("%s cannot be read back: %v", p.JSON(), err)
	}
	for _, serviceMap := range []bool{true, false} {
		r, err := p.Render(serviceMap)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := Parse(r, l); err != nil || len(n.Services) != len(p.Services) {
			t.Fatalf("%s cannot be read back: %v", r, err)
		}
	}
}

func FuzzProfile(f *testing.F) {
	seeds(f, func(s string) { f.Add([]byte(s)) })
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Parse(b, limits)
		if err != nil {
			problem(t, err)
			return
		}
		same(t, p)
	})
}

func FuzzProfilePatch(f *testing.F) {
	seeds(f, func(s string) {
		f.Add([]byte(s), []byte(`[{"op":"replace","path":"/nfStatus","value":"REGISTERED"},{"op":"add","path":"/load","value":50}]`))
		f.Add([]byte(s), []byte(`[{"op":"copy","from":"/nfServices/0","path":"/x"},{"op":"remove","path":"/nfServices/0/versions/0"}]`))
	})
	f.Fuzz(func(t *testing.T, b, patch []byte) {
		p, err := Parse(b, limits)
		if err != nil {
			return
		}
		before := string(p.JSON())
		n, err := p.Patch(patch, limits)
		if again, _ := Parse([]byte(before), Limits{1 << 30, limits.MaxDepth, limits.MaxServices, limits.MaxPatchOps}); string(p.JSON()) != before || !sameFields(p, again) {
			t.Fatal("the patch changed the old profile")
		}
		if err != nil {
			problem(t, err)
			return
		}
		if n.ID != p.ID {
			t.Fatal("the ID changed")
		}
		same(t, n)
	})
}

// sameFields compares by the services and texts: compiled patterns have no
// useful equality.
func sameFields(a, b *Profile) bool {
	if b == nil || a.ID != b.ID || a.Type != b.Type || a.Status != b.Status || len(a.Services) != len(b.Services) {
		return false
	}
	x, errX := a.Render(true)
	y, errY := b.Render(true)
	return errX == nil && errY == nil && string(x) == string(y)
}
