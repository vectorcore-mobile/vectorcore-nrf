package profile

import (
	"strings"
	"testing"
	"time"
)

// Others may be reading the profile that Complete and Suspended start from.
func TestCompleteLeavesTheOriginal(t *testing.T) {
	for _, s := range []string{
		with(`"load":1,"nfServices":[` + service(`"load":2`) + `]`),
		with(`"load":1,"nfServiceList":{"s":` + service(`"load":2`) + `}`),
	} {
		p := parsed(t, s)
		before := string(must(p.Render(true)))
		n, err := p.Complete(nil, Additions{HeartBeatTimer: 10, PLMNs: []PLMN{{MCC: "001", MNC: "01"}}, Now: time.Now()}, limits)
		if err != nil || strings.Count(string(n.JSON()), "loadTimeStamp") != 2 {
			t.Fatalf("%v", err)
		}
		if q := n.Suspended(); q.Status != StatusSuspended || n.Status != "REGISTERED" {
			t.Error("status")
		}
		if after := string(must(p.Render(true))); after != before {
			t.Errorf("changed to %s", after)
		}
		if strings.Contains(string(must(n.Render(true))), StatusSuspended) {
			t.Error("Suspended changed the original")
		}
	}
}
