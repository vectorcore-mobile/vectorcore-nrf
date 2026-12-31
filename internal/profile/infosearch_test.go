package profile

import (
	"slices"
	"strings"
	"testing"
)

const (
	plmn01  = `{"mcc":"001","mnc":"01"}`
	plmn99  = `{"mcc":"999","mnc":"70"}`
	snpn01  = `{"mcc":"001","mnc":"01","nid":"00000000001"}`
	upfOne  = `"upfInfo":{"sNssaiUpfInfoList":[{"sNssai":{"sst":1},"dnnUpfInfoList":[{"dnn":"internet"`
	upfEnd  = `}]}]`
	group1  = "0a0a0a0a-001-01-0b"
	session = `{"tmgi":{"mbsServiceId":"00000A","plmnId":` + plmn01 + `}}`
	ssm     = `{"ssm":{"sourceIpAddr":{"ipv4Addr":"192.0.2.1"},"destIpAddr":{"ipv4Addr":"232.0.0.1"}}}`
)

func of(nfType, attributes string) string {
	if attributes != "" {
		attributes = "," + attributes
	}
	return with(`"nfType":"` + nfType + `","plmnList":[` + plmn01 + `]` + attributes)
}

// Each: an NF, and the queries that find it or do not. The reasons are in the text
// of table 6.2.3.2.3.1-1 and of the xxxInfo, §6.1.6.2.6 to .109.
var infoSearches = []struct {
	nfType, info string
	yes, no      []string
}{
	// UPF, §6.1.6.2.13 to .15.
	{"UPF", upfOne + upfEnd + `}`,
		[]string{"dnn=internet", `snssais=[{"sst":1}]`, "tai=" + tai("000001"), "pdu-session-types=IPV4,IPV6", "smf-serving-area=a", "dnai-list=x",
			"upf-iwk-eps-ind=false", "ipups=false", "data-forwarding=false", "redundant-gtpu=false", "redundant-transport=false", "upf-ue-ip-addr-ind=false",
			"required-pfcp-features=01"},
		[]string{"dnn=ims", `snssais=[{"sst":2}]`, "upf-iwk-eps-ind=true", "ipups=true", "data-forwarding=true", "redundant-gtpu=true", "redundant-transport=true",
			"upf-ue-ip-addr-ind=true", `atsss-capability={"mptcp":true}`, "ipv4-index=1", "ipv6-index=1", `w-agf-info={"endpointFqdn":"a.example"}`}},
	{"UPF", upfOne + `,"dnaiList":["x","y"],"pduSessionTypes":["IPV4"],"ipv4IndexList":[1,"b"]` + upfEnd + `,"pduSessionTypes":["IPV4","IPV6"],
			"smfServingArea":["a","b"],"iwkEpsInd":true,"ueIpAddrInd":true,"redundantGtpu":true,"ipups":true,"dataForwarding":true,
			"atsssCapability":{"mptcp":true},"supportedPfcpFeatures":"0180","taiList":[` + tai("000001") + `],
			"tngfInfo":{"ipv4EndpointAddresses":["192.0.2.7"],"endpointFqdn":"T.example"}}`,
		[]string{"pdu-session-types=IPV4", "smf-serving-area=b", "dnai-list=z,y", "ipv4-index=1", `ipv4-index="b"`, "upf-iwk-eps-ind=true", "ipups=true", "data-forwarding=true",
			"redundant-gtpu=true", "upf-ue-ip-addr-ind=true", `atsss-capability={"mptcp":true,"atsssLL":false}`, "required-pfcp-features=01", "required-pfcp-features=0080",
			"required-pfcp-features=010000", "tai=" + tai("000001"), `tngf-info={"endpointFqdn":"t.example"}`, `tngf-info={"ipv4EndpointAddresses":["192.0.2.8","192.0.2.7"]}`},
		[]string{"pdu-session-types=IPV6", "pdu-session-types=IPV4,IPV6", "smf-serving-area=c", "dnai-list=z", "ipv4-index=2", "ipv6-index=1", "upf-iwk-eps-ind=false",
			"ipups=false", `atsss-capability={"mptcp":true,"atsssLL":true}`, "required-pfcp-features=02", "required-pfcp-features=8001", "required-pfcp-features=000001",
			"tai=" + tai("000002"), `tngf-info={"endpointFqdn":"u.example"}`, `twif-info={"endpointFqdn":"t.example"}`}},
	// The DNN has to be in the slice, and "the S-NSSAIs from the UpfInfo shall prevail".
	{"UPF", `"sNssais":[{"sst":3}],"upfInfo":{"sNssaiUpfInfoList":[{"sNssai":{"sst":1},"redundantTransport":true,"dnnUpfInfoList":[{"dnn":"a"}]},{"sNssai":{"sst":2},"dnnUpfInfoList":[{"dnn":"b"}]}]}`,
		[]string{`snssais=[{"sst":1}]&dnn=a`, "dnn=b", `redundant-transport=true&snssais=[{"sst":1}]`}, []string{`snssais=[{"sst":1}]&dnn=b`, `snssais=[{"sst":3}]`, `redundant-transport=true&snssais=[{"sst":2}]`}},
	{"UPF", "", []string{"dnn=a", "upf-iwk-eps-ind=false", "pdu-session-types=IPV4"}, []string{"upf-iwk-eps-ind=true", "ipv4-index=1"}},
	{"MB_UPF", `"mbUpfInfoList":{"1":{"sNssaiMbUpfInfoList":[{"sNssai":{"sst":1},"dnnUpfInfoList":[{"dnn":"a"}]}],"mbSmfServingArea":["m"],"supportedPfcpFeatures":"01"}}`,
		[]string{"dnn=a", "mbsmf-serving-area=m", "required-pfcp-features=01"}, []string{"dnn=b", "mbsmf-serving-area=n", "required-pfcp-features=02"}},

	// SMF, §6.1.6.2.12.
	{"SMF", `"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"a","dnaiList":["x"]},{"dnn":"b","dnaiList":["*"]},{"dnn":"c"}]}],
			"pgwFqdn":"pgw.example","pgwFqdnList":["pgw2.example"],"pgwIpAddrList":[{"ipv4Addr":"192.0.2.9"},{"ipv6Prefix":"2001:db8::/64"}],"smfUPRPCapability":true}`,
		[]string{"pgw-ind=true", "pgw=PGW.example", "pgw=pgw2.example", `pgw-ip={"ipv4Addr":"192.0.2.9"}`, `pgw-ip={"ipv6Addr":"2001:db8::7"}`, "dnn=a&dnai-list=x", "dnn=b&dnai-list=y", "dnn=c&dnai-list=y",
			"support-onboarding-capability=true", "support-onboarding-capability=false", "vsmf-support-ind=true"},
		[]string{"pgw-ind=false", "pgw=pgw3.example", `pgw-ip={"ipv4Addr":"192.0.2.8"}`, "dnn=a&dnai-list=y"}},
	{"SMF", "", []string{"pgw-ind=false", "dnai-list=x"}, []string{"pgw-ind=true", "pgw=pgw.example", "support-onboarding-capability=true"}},
	{"SMF", `"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"a"}]}],"vsmfSupportInd":false,"ismfSupportInd":true}`,
		[]string{"ismf-support-ind=true", "vsmf-support-ind=false"}, []string{"vsmf-support-ind=true"}}, // NOTE 15
	{"AMF", `"amfInfo":{"amfRegionId":"02","amfSetId":"001","guamiList":[{"plmnId":` + plmn01 + `,"amfId":"020040"}],"highLatencyCom":true}`,
		[]string{"high-latency-com=true", "support-onboarding-capability=false"}, []string{"support-onboarding-capability=true"}},
	{"AMF", "", nil, []string{"high-latency-com=true"}},

	// BSF, §6.1.6.2.21, and P-CSCF, .53.
	{"BSF", `"bsfInfo":{"dnnList":["ims"],"ipDomainList":["d1"],"ipv4AddressRanges":[{"start":"192.0.2.0","end":"192.0.2.127"}],
			"ipv6PrefixRanges":[{"start":"2001:db8::/40","end":"2001:db8:100::/40"}],"supiRanges":[{"start":"001010000000000","end":"001010000000009"}],"groupId":"g"}`,
		[]string{"ue-ipv4-address=192.0.2.127", "ue-ipv6-prefix=2001:db8:1ff:ffff::/64", "ip-domain=d1", "dnn=ims", "supi=imsi-001010000000009", "group-id-list=f,g"},
		[]string{"ue-ipv4-address=192.0.2.128", "ue-ipv6-prefix=2001:db8:200::/64", "ue-ipv6-prefix=2001:db8::/32", "ip-domain=d2", "dnn=internet", "supi=imsi-001010000000010", "gpsi=msisdn-1", "group-id-list=f"}},
	{"BSF", "", []string{"ue-ipv4-address=192.0.2.1", "ue-ipv6-prefix=2001:db8::/64", "ip-domain=d", "dnn=x", "supi=imsi-001010000000001", "gpsi=msisdn-1"}, []string{"supi=imsi-999700000000001"}},
	{"PCSCF", `"pcscfInfoList":{"a":{"dnnList":["ims"],"servedIpv4AddressRanges":[{"start":"192.0.2.0","end":"192.0.2.9"}]}}`,
		[]string{"dnn=ims", "ue-ipv4-address=192.0.2.9"}, []string{"dnn=internet", "ue-ipv4-address=192.0.2.10", "ue-ipv6-prefix=2001:db8::/64"}},
	{"PCSCF", "", []string{"dnn=ims"}, []string{"ue-ipv4-address=192.0.2.9", "ue-ipv6-prefix=2001:db8::/64"}},

	// CHF, §6.1.6.2.32, .34, and HSS, .57.
	{"CHF", `"chfInfo":{"supiRangeList":[{"pattern":"^imsi-00101.*$"}],"gpsiRangeList":[{"start":"100","end":"199"}],"plmnRangeList":[{"start":"12300","end":"123999"},{"start":"45601","end":"45605"},{"pattern":"^00101$"}]}`,
		[]string{"supi=imsi-001010000000001", "gpsi=msisdn-150", `chf-supported-plmn={"mcc":"123","mnc":"45"}`, `chf-supported-plmn={"mcc":"123","mnc":"456"}`, `chf-supported-plmn={"mcc":"456","mnc":"05"}`, "chf-supported-plmn=" + plmn01},
		[]string{"supi=imsi-999700000000001", "gpsi=msisdn-200", "chf-supported-plmn=" + plmn99, `chf-supported-plmn={"mcc":"456","mnc":"010"}`}},
	{"CHF", "", []string{"supi=imsi-001010000000001", "chf-supported-plmn=" + plmn99}, nil},
	{"HSS", `"hssInfoList":{"1":{"groupId":"h","imsiRanges":[{"start":"001010000000000","end":"001010000000009"}],"msisdnRanges":[{"start":"100","end":"199"}],"imsPublicIdentityRanges":[{"pattern":"^sip:.*@a.example$"}],
			"externalGroupIdentifiersRanges":[{"pattern":"^extgroupid-1@a$"}]}}`,
		[]string{"imsi=001010000000001", "msisdn=150", "ims-public-identity=sip:x@a.example", "ims-private-identity=001010000000001@ims.example", "group-id-list=h", "external-group-identity=extgroupid-1@a"},
		[]string{"imsi=001010000000010", "msisdn=200", "ims-public-identity=sip:x@b.example", "ims-private-identity=x@ims.example", "group-id-list=g", "external-group-identity=extgroupid-2@a"}},
	{"HSS", "", []string{"imsi=001010000000001", "ims-public-identity=sip:x@y"}, []string{"external-group-identity=extgroupid-1@a"}},

	// UDM, AUSF, UDR, PCF, UDSF, NSSAAF, TSCTSF.
	{"UDM", `"udmInfo":{"routingIndicators":["1","2"],"suciInfos":[{"routingInds":["1"],"hNwPubKeyIds":[5]},{"routingInds":["2"]}],"internalGroupIdentifiersRanges":[{"start":"0A0A0A0A-001-01-0a","end":"0a0a0a0a-001-01-0f"}]}`,
		[]string{"routing-indicator=1&home-pub-key-id=5", "routing-indicator=2&home-pub-key-id=0", "internal-group-identity=" + group1},
		[]string{"routing-indicator=1&home-pub-key-id=6", "internal-group-identity=0a0a0a0a-001-01-1b"}},
	{"UDM", "", []string{"home-pub-key-id=1"}, []string{"internal-group-identity=" + group1}},
	{"UDR", `"udrInfo":{"sharedDataIdRanges":[{"pattern":"^00101-sharedAmData.+$"}]}`, []string{"shared-data-id=00101-sharedAmData1"}, []string{"shared-data-id=99970-sharedAmData1"}},
	{"UDR", `"udrInfo":{"supiRanges":[{"start":"1","end":"2"}]}`, nil, []string{"shared-data-id=00101-sharedAmData1"}},
	{"UDR", "", []string{"shared-data-id=00101-sharedAmData1"}, nil},
	{"PCF", `"pcfInfo":{"v2xSupportInd":true,"v2xCapability":{"nrV2x":true},"proseCapability":{"proseL2RemoteUe":true}}`,
		[]string{"v2x-support-ind=true", "prose-support-ind=false", `v2x-capability={"nrV2x":true,"lteV2x":false}`, `prose-capability={"proseL2RemoteUe":true}`},
		[]string{"v2x-support-ind=false", "prose-support-ind=true", `v2x-capability={"nrV2x":true,"lteV2x":true}`, `prose-capability={"proseL3RemoteUe":true}`}},
	{"UDSF", `"udsfInfo":{"storageIdRanges":{"r1":[{"start":"10","end":"19"}]}}`, []string{"realm-id=r1", "realm-id=r1&storage-id=15", "supi=imsi-999700000000001"}, []string{"realm-id=r2", "realm-id=r1&storage-id=20"}},
	{"UDSF", "", []string{"realm-id=r1"}, nil},
	{"NSSAAF", `"nssaafInfo":{"supiRanges":[{"start":"001010000000000","end":"001010000000009"}]}`, []string{"supi=imsi-001010000000001"}, []string{"supi=imsi-001010000000010", "internal-group-identity=" + group1}},
	{"TSCTSF", `"tsctsfInfoList":{"1":{"sNssaiInfoList":{"a":{"sNssai":{"sst":1},"dnnInfoList":[{"dnn":"*"}]}}}}`,
		[]string{`snssais=[{"sst":1}]&dnn=x`, "internal-group-identity=" + group1, "external-group-identity=extgroupid-1@a", "gpsi=msisdn-1"}, []string{`snssais=[{"sst":2}]`}},

	// NEF, §6.1.6.2.48 to .50.
	{"NEF", `"nefInfo":{"nefId":"n1","pfdData":{"appIds":["a1","a2"]},"afEeData":{"afEvents":["E1","E2"],"afIds":["f1"]},"dnaiList":["x"],"taiList":[` + tai("000001") + `,` + tai("000002") + `],"uasNfFunctionalityInd":true}`,
		[]string{"nef-id=n1", `pfd-data={"appIds":["a9","a1"]}`, `af-ee-data={"afEvents":["E1"]}`, `af-ee-data={"afEvents":["E1","E2"],"afIds":["f1"],"appIds":["any"]}`, "dnai-list=x", "uas-nf-functionality-ind=true",
			"tai-list=[" + tai("000001") + "," + tai("000002") + "]"},
		[]string{"nef-id=n2", `pfd-data={"appIds":["a9"]}`, `pfd-data={"afIds":["a1"]}`, `af-ee-data={"afEvents":["E1","E3"]}`, `af-ee-data={"afEvents":["E1"],"afIds":["f2"]}`, "dnai-list=y", "tai-list=[" + tai("000001") + "," + tai("000003") + "]"}},
	{"NEF", "", []string{`pfd-data={"appIds":["a9"]}`, "dnai-list=y", "tai=" + tai("000001")}, []string{"nef-id=n1", `af-ee-data={"afEvents":["E1"]}`, "uas-nf-functionality-ind=true"}},

	// NWDAF, .45, .76, .84; DCCF, .80; MFAF, .75.
	{"NWDAF", `"nwdafInfo":{"eventIds":["A","B"],"nwdafEvents":["C"],"nwdafCapability":{"analyticsAggregation":true},"servingNfTypeList":["AMF"],"servingNfSetIdList":["set1"],
			"mlAnalyticsList":[{"mlAnalyticsIds":["C"],"snssaiList":[{"sst":1}]}],"taiList":[` + tai("000001") + `]}`,
		[]string{"event-id-list=A,B", "nwdaf-event-list=C", "analytics-aggregation-ind=true", "analytics-metadata-prov-ind=false", "serving-nf-type=AMF", "serving-nf-set-id=set1", `ml-analytics-info-list=[{"mlAnalyticsIds":["X"]},{"mlAnalyticsIds":["C"]}]`,
			`ml-analytics-info-list=[{"snssaiList":[{"sst":1}]}]`},
		[]string{"event-id-list=A,X", "nwdaf-event-list=A", "analytics-aggregation-ind=false", "analytics-metadata-prov-ind=true", "serving-nf-type=SMF", "serving-nf-set-id=set2", `ml-analytics-info-list=[{"mlAnalyticsIds":["C"],"snssaiList":[{"sst":2}]}]`, "tai=" + tai("000002")}},
	{"NWDAF", "", []string{"event-id-list=A", "nwdaf-event-list=A", "serving-nf-type=SMF"}, []string{`ml-analytics-info-list=[{"mlAnalyticsIds":["C"]}]`}},
	{"DCCF", `"dccfInfo":{"servingNfTypeList":["AMF"]}`, []string{"serving-nf-type=AMF", "serving-nf-set-id=x"}, []string{"serving-nf-type=SMF"}},
	{"MFAF", `"mfafInfo":{"servingNfSetIdList":["s"]}`, []string{"serving-nf-type=AMF", "serving-nf-set-id=s"}, []string{"serving-nf-set-id=x"}},

	// LMF, .46, and GMLC, .47.
	{"LMF", `"lmfInfo":{"lmfId":"l1","servingAnNodeTypes":["GNB"],"servingRatTypes":["NR"]}`, []string{`lmf-id="l1"`, "lmf-id=l1", `an-node-type="GNB"`, `rat-type="NR"`, `client-type="X"`},
		[]string{`lmf-id="l2"`, `an-node-type="NG_ENB"`, `rat-type="EUTRA"`}},
	{"LMF", `"lmfInfo":{"servingClientTypes":["EMERGENCY_SERVICES"]}`, []string{`client-type="EMERGENCY_SERVICES"`, "target-nf-instance-id=" + id}, []string{`client-type="X"`, "", `rat-type="NR"`}},
	{"GMLC", `"gmlcInfo":{"gmlcNumbers":["12345"]}`, []string{"gmlc-number=12345"}, []string{"gmlc-number=12346"}},

	// NSACF, .81, .82, and EASDF, .77 to .79.
	{"NSACF", `"nsacfInfoList":{"1":{"nsacfCapability":{"supportUeSAC":true},"nsacSaiList":["s1"]}}`, []string{`nsacf-capability={"supportUeSAC":true}`, "supportUeSAC=true&supportPduSAC=false", "nsac-sai=s1"},
		[]string{`nsacf-capability={"supportPduSAC":true}`, "supportPduSAC=true", "nsac-sai=s2"}},
	{"NSACF", `"nsacfInfoList":{"1":{"nsacfCapability":{},"nsacSaiList":["ENTIRE_PLMN"]}}`, []string{"nsac-sai=s2"}, nil},
	{"EASDF", `"easdfInfoList":{"1":{"sNssaiEasdfInfoList":[{"sNssai":{"sst":1},"dnnEasdfInfoList":[{"dnn":"a","dnaiList":["x"]}]}],"upfN6IpAddressList":[{"ipv4Addr":"192.0.2.5"}]}}`,
		[]string{"dnn=a&dnai-list=x", `upf-n6-ip={"ipv4Addr":"192.0.2.5"}`}, []string{"dnn=a&dnai-list=y", "dnn=b", `snssais=[{"sst":2}]`, `upf-n6-ip={"ipv4Addr":"192.0.2.6"}`}},

	// SCP, .65, and SEPP, .72.
	{"SCP", `"scpInfo":{"addressDomains":["^.*[.]example$"],"ipv4Addresses":["192.0.2.1"],"ipv4AddrRanges":[{"start":"192.0.2.8","end":"192.0.2.9"}],"servedNfSetIdList":["s"],"remotePlmnList":[` + plmn99 + `],"ipReachability":"IPV4"}`,
		[]string{"address-domain=a.example", "ipv4-addr=192.0.2.1", "ipv4-addr=192.0.2.8", "served-nf-set-id=s", "remote-plmn-id=" + plmn99},
		[]string{"address-domain=a.test", "ipv4-addr=192.0.2.2", "ipv6-prefix=2001:db8::/64", "served-nf-set-id=x", "remote-plmn-id=" + plmn01, "remote-snpn-id=" + snpn01}},
	{"SCP", "", []string{"address-domain=a.test", "ipv4-addr=192.0.2.2", "ipv6-prefix=2001:db8::/64", "served-nf-set-id=x"}, []string{"remote-plmn-id=" + plmn01, "remote-snpn-id=" + snpn01}},
	{"SEPP", "", []string{"remote-plmn-id=" + plmn01}, []string{"remote-snpn-id=" + snpn01}},
	{"SEPP", `"seppInfo":{"remotePlmnList":[` + plmn99 + `],"remoteSnpnList":[` + snpn01 + `]}`, []string{"remote-plmn-id=" + plmn99, "remote-snpn-id=" + snpn01}, []string{"remote-plmn-id=" + plmn01}},

	// MB-SMF, .85 to .89.
	{"MB_SMF", `"mbSmfInfoList":{"1":{"tmgiRangeList":{"a":{"mbsServiceIdStart":"000000","mbsServiceIdEnd":"0000FF","plmnId":` + plmn01 + `}},"taiList":[` + tai("000001") + `]}}`,
		[]string{"mbs-session-id-list=[" + session + "]", "mbs-session-id-list=[" + ssm + "," + session + "]&tai=" + tai("000001")},
		[]string{"mbs-session-id-list=[" + ssm + "]", "mbs-session-id-list=[" + session + "]&tai=" + tai("000002"), "mbs-session-id-list=[" + session + "]&area-session-id=1", `mbs-session-id-list=[{"tmgi":{"mbsServiceId":"000100","plmnId":` + plmn01 + `}}]`}},
	{"MB_SMF", `"mbSmfInfoList":{"1":{"taiList":[` + tai("000009") + `],"mbsSessionList":{"a":{"mbsSessionId":` + ssm + `,"mbsAreaSessions":{"7":{"areaSessionId":7,"mbsServiceArea":{"taiList":[` + tai("000001") + `]}}}}}}}`,
		[]string{"mbs-session-id-list=[" + ssm + "]", "mbs-session-id-list=[" + ssm + "]&area-session-id=7", "mbs-session-id-list=[" + ssm + "]&tai=" + tai("000001")},
		[]string{"mbs-session-id-list=[" + session + "]", "mbs-session-id-list=[" + ssm + "]&area-session-id=8", "mbs-session-id-list=[" + ssm + "]&tai=" + tai("000009")}},

	// Default notification subscriptions, .4.
	{"LMF", `"defaultNotificationSubscriptions":[{"notificationType":"N1_MESSAGES","callbackUri":"http://192.0.2.1/","n1MessageClass":"LPP"},{"notificationType":"LOCATION_NOTIFICATION","callbackUri":"http://192.0.2.1/"}]`,
		[]string{"notification-type=N1_MESSAGES", "notification-type=N1_MESSAGES&n1-msg-class=LPP", "notification-type=LOCATION_NOTIFICATION"},
		[]string{"notification-type=N1_MESSAGES&n1-msg-class=SM", "notification-type=N2_INFORMATION", "notification-type=LOCATION_NOTIFICATION&n1-msg-class=LPP"}},
	{"AF", `"nfServices":[` + service(`"defaultNotificationSubscriptions":[{"notificationType":"N2_INFORMATION","callbackUri":"http://192.0.2.1/","n2InformationClass":"NRPPa"}]`) + `]`,
		[]string{"notification-type=N2_INFORMATION&n2-info-class=NRPPa"}, []string{"notification-type=N2_INFORMATION&n2-info-class=SM"}},
}

func TestInfoSearch(t *testing.T) {
	for _, tt := range infoSearches {
		p := parsed(t, of(tt.nfType, tt.info))
		for want, queries := range map[bool][]string{true: tt.yes, false: tt.no} {
			for _, query := range queries {
				var pairs []string
				if query != "" {
					pairs = strings.Split(query, "&")
				}
				s := search(t, tt.nfType, pairs...)
				if s.Ignored != nil {
					t.Errorf("%s %s: ignored %v", tt.nfType, query, s.Ignored)
				}
				m, why := s.Match(p, Serving)
				if (m != nil) != want {
					t.Errorf("%s with %.200s\n  %s: found %v, %q", tt.nfType, tt.info, query, m != nil, why)
				}
				if m == nil && why != "" && !strings.Contains(query, why) && query != "" && why != "client-type" {
					t.Errorf("%s %s: why is %q", tt.nfType, query, why)
				}
			}
		}
	}
}

// One entry of a list has to fulfil everything.
func TestInfoOneEntry(t *testing.T) {
	entry := func(dnn, address string) string {
		return `{"dnnList":["` + dnn + `"],"ipv4AddressRanges":[{"start":"` + address + `","end":"` + address + `"}]}`
	}
	p := parsed(t, of("BSF", `"bsfInfoList":{"1":`+entry("a", "192.0.2.1")+`,"2":`+entry("b", "192.0.2.2")+`}`))
	for query, want := range map[string]bool{"dnn=a ue-ipv4-address=192.0.2.1": true, "dnn=b ue-ipv4-address=192.0.2.2": true, "dnn=a ue-ipv4-address=192.0.2.2": false} {
		if m, _ := search(t, "BSF", strings.Fields(query)...).Match(p, Serving); (m != nil) != want {
			t.Error(query, m != nil)
		}
	}
}

func TestInfoRefused(t *testing.T) {
	for target, queries := range map[string][]string{
		"UPF":    {"upf-iwk-eps-ind=1", "required-pfcp-features=123", "atsss-capability=x", `atsss-capability={"mptcp":1}`, "ipv4-index={}", "pdu-session-types=", "w-agf-info={}"},
		"AMF":    {"high-latency-com=false", "preferred-tai=x", "preferred-nf-instances=x", "preferred-full-plmn=yes"}, // "Presence of this IE with false value shall be prohibited"
		"SMF":    {"pgw=-", `pgw-ip={}`, `pgw-ip={"ipv4Addr":"192.0.2.1","ipv6Addr":"2001:db8::1"}`, "vsmf-support-ind=1"},
		"BSF":    {"ue-ipv4-address=2001:db8::1", "ue-ipv6-prefix=2001:db8::1", "ue-ipv6-prefix=192.0.2.0/24"},
		"HSS":    {"imsi=1234", "imsi=x"},
		"UDM":    {"internal-group-identity=x", "home-pub-key-id=x", "home-pub-key-id=256"},
		"NEF":    {`af-ee-data={}`, "tai-list=[]"},
		"MB_SMF": {"mbs-session-id-list=[{}]", "area-session-id=65536"},
		"SEPP":   {"remote-snpn-id=" + plmn01},
	} {
		for _, query := range queries {
			_, err := ParseSearch(q("target-nf-type="+target, "requester-nf-type=AMF", query), ours)
			name, _, _ := strings.Cut(query, "=")
			if err == nil {
				t.Errorf("%s %s: accepted", target, query)
			} else if p := problem(t, err); p.Cause != "OPTIONAL_QUERY_PARAM_INCORRECT" || p.InvalidParams[0].Param != "query: "+name {
				t.Errorf("%s %s: %v", target, query, p)
			}
		}
	}
	for _, bad := range []string{
		of("UPF", `"upfInfo":{}`), of("BSF", `"bsfInfo":{"ipv4AddressRanges":[{"start":"192.0.2.2","end":"192.0.2.1"}]}`), of("BSF", `"bsfInfo":{"ipv6PrefixRanges":[{"start":"x","end":"2001:db8::/32"}]}`),
		of("NSACF", `"nsacfInfo":{}`), of("SMF", `"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"a"}]}],"pgwIpAddrList":[{}]}`),
		of("LMF", `"defaultNotificationSubscriptions":[{}]`), of("MB_SMF", `"mbSmfInfoList":{"1":{"mbsSessionList":{"a":{"mbsSessionId":{}}}}}`), of("SCP", `"scpInfo":{"ipv4Addresses":["x"]}`),
	} {
		if _, err := Parse([]byte(bad), limits); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestPreferences(t *testing.T) {
	smf := func(more string) string {
		return `"smfInfo":{"sNssaiSmfInfoList":[{"sNssai":{"sst":1},"dnnSmfInfoList":[{"dnn":"a"}]}]` + more + `}`
	}
	versions := `"nfServices":[` + service(`"versions":[{"apiVersionInUri":"v1","apiFullVersion":"1.2.4.operator-ext"}],"supportedVendorSpecificFeatures":{"000123":[{"featureName":"F","featureVersion":"1"},{"featureName":"G","featureVersion":"2"}]}`) + `]`
	const f, g = `{"featureName":"F","featureVersion":"1"}`, `{"featureName":"G","featureVersion":"3"}`
	version := func(v string) string { return `preferred-api-versions={"nsmf-pdusession":"` + v + `"}` }
	for _, tt := range []struct {
		nfType, info string
		yes, no      []string
	}{
		{"SMF", smf(`,"pgwFqdn":"p.example","vsmfSupportInd":true`), []string{"preferred-pgw-ind=true", "vsmf-support-ind=true", "preferred-full-plmn=true"}, []string{"preferred-pgw-ind=false", "ismf-support-ind=true"}},
		{"SMF", smf(`,"taiList":[` + tai("000001") + `]`), []string{"preferred-pgw-ind=false", "preferred-tai=" + tai("000001"), "preferred-full-plmn=false"}, []string{"preferred-pgw-ind=true", "preferred-full-plmn=true", "preferred-tai=" + tai("000002")}},
		{"SMF", versions, []string{version("=1.2.4.operator-ext"), version("1.2.4.operator-ext"), version(">1.2.3"), version(">=1.2.4"), version("<1.10.0"), version("<=1.2.4"), version("^1"), version("^1.9.9"),
			`preferred-vendor-specific-features={"nsmf-pdusession":{"000123":[` + f + `]}}`},
			[]string{version("1.2.4"), version(">1.2.4"), version("<1.2.4"), version("^2"), version("~1.2.4"), version(">x"), `preferred-api-versions={"nsmf-pdusession":"^1","other":"^1"}`,
				`preferred-vendor-specific-features={"nsmf-pdusession":{"000123":[` + f + `,` + g + `]}}`, `preferred-vendor-specific-features={"nsmf-pdusession":{"000124":[` + f + `]}}`,
				`preferred-vendor-specific-nf-features={"000123":[` + f + `]}`}},
		{"SMF", `"supportedVendorSpecificFeatures":{"000123":[` + f + `]},"collocatedNfInstances":[{"nfInstanceId":"` + id + `","nfType":"MB_SMF"}],"locality":"x"`,
			[]string{`preferred-vendor-specific-nf-features={"000123":[` + f + `]}`, "preferred-collocated-nf-types=MB_SMF", "preferred-locality=x"}, []string{"preferred-collocated-nf-types=UPF", "preferred-locality=y"}},
		{"NWDAF", `"nwdafInfo":{"eventIds":["A"],"nwdafEvents":["B"],"analyticsDelay":10}`, []string{`preferred-analytics-delays={"A":10}`}, []string{`preferred-analytics-delays={"A":9}`, `preferred-analytics-delays={"X":10}`}},
		{"LMF", `"lmfInfo":{"servingClientTypes":["E"]}`, []string{`client-type="E"`}, nil},
		{"LMF", "", nil, []string{`client-type="E"`}},
	} {
		p := parsed(t, of(tt.nfType, tt.info))
		for want, queries := range map[bool][]string{true: tt.yes, false: tt.no} {
			for _, query := range queries {
				s := search(t, tt.nfType, query)
				if len(s.Preferences) != 1 {
					t.Fatal(query, s.Preferences)
				}
				if got := s.Fits(&s.Preferences[0], p); got != want {
					t.Errorf("%s %s: %v", tt.nfType, query, got)
				}
				if m, why := s.Match(p, Serving); m == nil { // it is only preferred
					t.Errorf("%s %s: not found, %s", tt.nfType, query, why)
				}
			}
		}
	}
}

func TestPrecedence(t *testing.T) {
	names := func(s *Search) (out []string) {
		for _, p := range s.Preferences {
			n := p.Name
			if p.Only {
				n += "!"
			}
			out = append(out, n)
		}
		return out
	}
	query := []string{"preferred-locality=x", "preferred-tai=" + tai("000001"), "preferred-pgw-ind=true"}
	if got := names(search(t, "SMF", query...)); !slices.Equal(got, []string{"preferred-tai!", "preferred-pgw-ind!", "preferred-locality"}) {
		t.Error(got)
	}
	if got := names(search(t, "SMF", append(query, "preferences-precedence=preferred-pgw-ind,preferred-locality")...)); !slices.Equal(got, []string{"preferred-pgw-ind!", "preferred-locality", "preferred-tai"}) {
		t.Error(got)
	}
}

func TestEveryPreferenceIsKnown(t *testing.T) {
	for name, p := range params {
		if known := slices.ContainsFunc(preferences, func(x Preference) bool { return x.Name == name }); known != (p.pref != nil) {
			t.Error(name)
		}
	}
}
