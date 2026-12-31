package disc

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"vectorcore-nrf/internal/profile"
)

func TestExplain(t *testing.T) {
	n := start(t)
	tai := func(tac string) string { return `{"plmnId":{"mcc":"001","mnc":"01"},"tac":"` + tac + `"}` }
	smf := func(dnn, tac string) string {
		return `,"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"` + dnn + `"}]}],"taiList":[` + tai(tac) + `]}`
	}
	service := func(id, name, more string) string {
		return `{"serviceInstanceId":"` + id + `","serviceName":"` + name + `","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]` + more + `}`
	}
	n.put(t, 1, "SMF", smf("internet", "000001")+`,"priority":1,"nfServices":[`+service("a", "nsmf-pdusession", "")+`,`+service("b", "nsmf-event-exposure", "")+`]`)
	n.put(t, 2, "SMF", smf("ims", "000001")+`,"nfServices":[`+service("a", "nsmf-pdusession", "")+`]`)
	n.put(t, 3, "SMF", smf("internet", "000002")+`,"nfServices":[`+service("a", "nsmf-pdusession", `,"allowedNfTypes":["PCF"]`)+`]`)
	n.put(t, 4, "SMF", smf("internet", "000002")+`,"priority":2,"nfServices":[`+service("a", "nsmf-pdusession", "")+`]`)
	n.put(t, 5, "UDM", "")

	for _, tt := range []struct{ query, want string }{
		{"dnn=internet&service-names=nsmf-pdusession", "1:[,service-names] 4:[] 2:dnn[] 3:allowedNfTypes[allowedNfTypes]"},
		{"dnn=internet&service-names=nsmf-pdusession&limit=1", "1:[,service-names] 4:limit[] 2:dnn[] 3:allowedNfTypes[allowedNfTypes]"},
		{"service-names=nsmf-pdusession&max-payload-size=1", "1:[,service-names] 4:max-payload-size[] 2:max-payload-size[] 3:allowedNfTypes[allowedNfTypes]"},
		{"service-names=nsmf-pdusession&preferred-tai=" + url.QueryEscape(tai("000001")), "1:[,service-names] 2:[] 3:allowedNfTypes[allowedNfTypes] 4:preferred-tai[]"},
		{"service-names=nsmf-pdusession&preferred-nf-instances=" + number(4), "4:[] 3:allowedNfTypes[allowedNfTypes] 1:preferred-nf-instances[,service-names] 2:preferred-nf-instances[]"},
	} {
		x, err := n.Explain("requester-nf-type=AMF&target-nf-type=SMF&" + tt.query)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range x.Verdicts {
			got = append(got, fmt.Sprintf("%s:%s[%s]", v.Profile.ID[35:], v.Why, strings.Join(v.Services, ",")))
		}
		if strings.Join(got, " ") != tt.want || x.OtherTypes != 1 {
			t.Errorf("%s:\n got  %s\n want %s", tt.query, strings.Join(got, " "), tt.want)
		}
	}
	if c := &n.Counters; c.Found.Load()+c.Empty.Load()+c.Refused.Load() != 0 || n.log.Len() > 0 {
		t.Error("an explanation counts as a discovery")
	}
	if _, err := n.Explain("target-nf-type=SMF"); err == nil {
		t.Error("no error")
	}
}

// An explanation has to agree with the answer an NF gets: the same NFs in the
// same order, with the same services.
func TestExplainAgrees(t *testing.T) {
	n := start(t)
	for i := range 40 {
		more := fmt.Sprintf(`,"priority":%d,"locality":"l%d","x":"%s"`, i%7, i%3, strings.Repeat("x", i*50))
		if i%5 > 0 {
			more += fmt.Sprintf(`,"sNssais":[{"sst":%d}]`, i%5)
		}
		if i%4 == 0 {
			more += `,"allowedNfTypes":["PCF"]`
		}
		more += fmt.Sprintf(`,"nfServices":[{"serviceInstanceId":"s","serviceName":"n%d","scheme":"http","nfServiceStatus":"REGISTERED","versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.0.0"}]}]`, i%2)
		n.put(t, i, []string{"PCF", "AMF"}[i/30], more)
	}
	some := false
	for _, a := range []string{"", "&service-names=n0", "&service-names=n0,n1"} {
		for _, b := range []string{"", "&snssais=" + url.QueryEscape(`[{"sst":2}]`)} {
			for _, c := range []string{"", "&limit=3", "&max-payload-size=2", "&limit=100"} {
				for _, d := range []string{"", "&preferred-locality=l1", "&preferred-nf-instances=" + number(6) + "," + number(7)} {
					query := "PCF" + a + b + c + d
					var real struct {
						NFInstances []struct {
							NFInstanceID string
							NFServices   []struct{ ServiceInstanceID string }
						}
						NumNFInstComplete int
					}
					if err := json.Unmarshal(n.get(uri+query).Body.Bytes(), &real); err != nil {
						t.Fatal(err)
					}
					x, err := n.Explain(strings.TrimPrefix(uri+query, "/nnrf-disc/v1/nf-instances?"))
					if err != nil {
						t.Fatal(err)
					}
					if x.Returned != len(real.NFInstances) || len(x.Verdicts)+x.OtherTypes != 40 || real.NumNFInstComplete != 0 && real.NumNFInstComplete != x.Matching {
						t.Errorf("%s: %d returned, %d matching", query, x.Returned, x.Matching)
					}
					for i, v := range x.Verdicts {
						if (v.Why == "") != (i < x.Returned) {
							t.Errorf("%s: %d is %q", query, i, v.Why)
						}
						if i >= x.Returned {
							continue
						}
						some = true
						services := strings.Count(strings.Join(v.Services, "")+"|", "|")
						if v.Services[0] != "" {
							services = 0
						}
						if r := real.NFInstances[i]; r.NFInstanceID != v.Profile.ID || len(r.NFServices) != services {
							t.Errorf("%s: %d is %s, explained %s", query, i, r.NFInstanceID, v.Profile.ID)
						}
					}
				}
			}
		}
	}
	if !some {
		t.Error("nothing was compared")
	}
}

func TestExplainBackup(t *testing.T) {
	const g = `{"plmnId":{"mcc":"001","mnc":"01"},"amfId":"000001"}`
	n := start(t)
	n.put(t, 1, "AMF", `,"amfInfo":{"amfRegionId":"00","amfSetId":"000","guamiList":[`+g+`]}`)
	if err := n.store.Remove(number(1), ""); err != nil {
		t.Fatal(err)
	}
	x, err := n.Explain("requester-nf-type=SMF&target-nf-type=AMF&guami=" + url.QueryEscape(g))
	if err != nil || x.Role != profile.BackupRemoval {
		t.Error(x, err)
	}
}
