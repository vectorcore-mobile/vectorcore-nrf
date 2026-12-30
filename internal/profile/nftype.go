package profile

// nfTypes are those of TS 29.510 §6.1.6.3.3.
var nfTypes = map[string]bool{}

func init() {
	for _, t := range []string{"NRF", "UDM", "AMF", "SMF", "AUSF", "NEF", "PCF", "SMSF", "NSSF", "UDR", "LMF", "GMLC", "5G_EIR", "SEPP", "UPF",
		"N3IWF", "AF", "UDSF", "BSF", "CHF", "NWDAF", "PCSCF", "CBCF", "UCMF", "HSS", "SOR_AF", "SPAF", "MME", "SCSAS", "SCEF", "SCP", "NSSAAF",
		"ICSCF", "SCSCF", "DRA", "IMS_AS", "AANF", "5G_DDNMF", "NSACF", "MFAF", "EASDF", "DCCF", "MB_SMF", "TSCTSF", "ADRF", "GBA_BSF", "CEF",
		"MB_UPF", "NSWOF", "PKMF", "MNPF", "SMS_GMSC", "SMS_IWMSC", "MBSF", "MBSTF", "PANF", "IP_SM_GW", "SMS_ROUTER"} {
		nfTypes[t] = true
	}
}

// KnownType tells if the standard has the type of NF. An NF may register with
// another one, from a later release.
func KnownType(t string) bool { return nfTypes[t] }
