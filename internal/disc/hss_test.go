package disc

import (
	"encoding/json"
	"strings"
	"testing"
)

// The four NFs of vectorcore-hss, as it registered them on 2026-12-30 (36afbe5),
// with other addresses and without instance IDs and names.
func hss(t testing.TB, n *nrf) {
	service := func(name string, versions ...string) string {
		var l []string
		for _, v := range versions {
			l = append(l, `{"apiFullVersion":"`+v+`.0.0","apiVersionInUri":"v`+v+`"}`)
		}
		return `{"ipEndPoints":[{"ipv4Address":"192.0.2.1","port":7777}],"nfServiceStatus":"REGISTERED","scheme":"http","serviceInstanceId":"` + name +
			`","serviceName":"` + name + `","versions":[` + strings.Join(l, ",") + `]}`
	}
	const plmn = `,"plmnList":[{"mcc":"001","mnc":"01"}]`
	n.put(t, 1, "UDM", plmn+`,"priority":5,"allowedNfTypes":["AUSF","AMF","SMF","PCF","NEF"],"nfServices":[`+
		service("nudm-ueau", "1", "2")+`,`+service("nudm-sdm", "1", "2")+`,`+service("nudm-uecm", "1")+`]`)
	n.put(t, 2, "UDR", plmn+`,"priority":5,"allowedNfTypes":["UDM","PCF","NEF"],"udrInfo":{"supportedDataSets":["POLICY","P_UE"]},"nfServices":[`+
		service("nudr-dr", "1", "2")+`]`)
	n.put(t, 3, "PCF", plmn+`,"allowedNfTypes":["AMF","SMF","AF","PCSCF","UDM","NRF"],"nfServices":[`+service("npcf-smpolicycontrol", "1")+`,`+
		service("npcf-am-policy-control", "1")+`,`+service("npcf-policyauthorization", "1")+`]`)
	n.put(t, 4, "AUSF", plmn+`,"allowedNfTypes":["AMF","UDM"],"nfServices":[`+service("nausf-auth", "1")+`]`)
}

// Who finds what of our HSS.
func TestHSS(t *testing.T) {
	n := start(t)
	hss(t, n)
	for _, tt := range []struct{ requester, target, service, more, want string }{
		{"AUSF", "UDM", "nudm-ueau", "", "1"},
		{"AUSF", "UDM", "nudm-ueau", "&requester-nf-instance-id=" + number(4), "1"}, // as its own AUSF asks
		{"AUSF", "UDM", "nudm-ueau", "&supi=imsi-001010000000001", "1"},             // no udmInfo: all SUPIs of the PLMN
		{"AUSF", "UDM", "nudm-ueau", "&supi=imsi-999700000000001", ""},
		{"AMF", "UDM", "nudm-sdm", "", "1"},
		{"SMF", "UDM", "nudm-uecm", "", "1"},
		{"UPF", "UDM", "nudm-sdm", "", ""}, // allowedNfTypes
		{"PCF", "UDR", "nudr-dr", "&data-set=POLICY", "2"},
		{"PCF", "UDR", "nudr-dr", "&data-set=SUBSCRIPTION", ""},
		{"AMF", "UDR", "nudr-dr", "", ""},
		{"SMF", "PCF", "npcf-smpolicycontrol", "&dnn=internet", "3"}, // no pcfInfo: any DNN
		{"AMF", "PCF", "npcf-am-policy-control", "", "3"},
		{"PCSCF", "PCF", "npcf-policyauthorization", "", "3"},
		{"AMF", "AUSF", "nausf-auth", "&routing-indicator=0", "4"},
		{"SMF", "AUSF", "nausf-auth", "", ""},
	} {
		w := n.get("/nnrf-disc/v1/nf-instances?requester-nf-type=" + tt.requester + "&target-nf-type=" + tt.target + "&service-names=" + tt.service + tt.more)
		var r struct {
			NFInstances []struct {
				NFInstanceID string
				NFServices   []struct{ ServiceName string }
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &r); w.Code != 200 || err != nil {
			t.Fatal(w.Code, w.Body)
		}
		got := ""
		for _, i := range r.NFInstances {
			got += i.NFInstanceID[35:]
			if len(i.NFServices) != 1 || i.NFServices[0].ServiceName != tt.service {
				t.Errorf("%+v: %+v", tt, i.NFServices)
			}
		}
		if got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}
