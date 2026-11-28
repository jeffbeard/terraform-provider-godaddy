package provider

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

func num(n int64) *int64   { return &n }
func str(s string) *string { return &s }
func apiInt(n int) *int    { return &n }

func TestCanonicalHost(t *testing.T) {
	for in, want := range map[string]string{
		"mx1.example.net":   "mx1.example.net",
		"MX1.Example.NET":   "mx1.example.net",
		"mx1.example.net.":  "mx1.example.net",
		"mx1.example.net..": "mx1.example.net",
		".":                 "",
		"@":                 "@",
	} {
		if got := canonicalHost(in); got != want {
			t.Errorf("canonicalHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalIPv6(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"2001:db8::1", "2001:db8::1", true},
		{"2001:0DB8:0000:0000:0000:0000:0000:0001", "2001:db8::1", true},
		{"2001:DB8::1", "2001:db8::1", true},
		{"192.0.2.1", "", false},
		{"not an address", "", false},
		{"fe80::1%eth0", "", false},
	}
	for _, tc := range cases {
		got, ok := canonicalIPv6(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("canonicalIPv6(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFromAPI(t *testing.T) {
	t.Run("MX keeps priority and lower-cases the host", func(t *testing.T) {
		got, ttls := fromAPI("MX", []api.Record{
			{Name: "@", Type: "MX", Data: "MX1.example.net.", TTL: 3600, Priority: apiInt(10), Weight: apiInt(5)},
		})
		want := []record{{Data: "mx1.example.net", Priority: num(10)}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if !reflect.DeepEqual(ttls, []int64{3600}) {
			t.Errorf("ttls = %v", ttls)
		}
	})

	t.Run("A drops every field but data", func(t *testing.T) {
		got, _ := fromAPI("A", []api.Record{
			{Data: "192.0.2.1", TTL: 600, Priority: apiInt(0), Port: apiInt(1), Service: "_x", Tag: "issue"},
		})
		want := []record{{Data: "192.0.2.1"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("AAAA in long upper-case form is shortened", func(t *testing.T) {
		got, _ := fromAPI("AAAA", []api.Record{{Data: "2001:0DB8:0000:0000:0000:0000:0000:0001", TTL: 600}})
		if len(got) != 1 || got[0].Data != "2001:db8::1" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("TXT is not changed", func(t *testing.T) {
		got, _ := fromAPI("TXT", []api.Record{{Data: "\"V=spf1 -ALL\".", TTL: 600}})
		if len(got) != 1 || got[0].Data != "\"V=spf1 -ALL\"." {
			t.Errorf("got %v", got)
		}
	})

	t.Run("SRV keeps its five fields and a missing number reads as zero", func(t *testing.T) {
		got, _ := fromAPI("SRV", []api.Record{
			{Data: "SIP.example.net", TTL: 3600, Priority: apiInt(1), Port: apiInt(5060), Service: "_SIP", Protocol: "_tcp"},
		})
		want := []record{{Data: "sip.example.net", Priority: num(1), Weight: num(0), Port: num(5060), Service: str("_sip"), Protocol: str("_tcp")}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("CAA keeps flags and tag", func(t *testing.T) {
		got, _ := fromAPI("CAA", []api.Record{{Data: "letsencrypt.org", TTL: 3600, Flags: apiInt(0), Tag: "issue"}})
		want := []record{{Data: "letsencrypt.org", Flags: num(0), Tag: str("issue")}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("mixed TTLs are all reported, lowest first", func(t *testing.T) {
		_, ttls := fromAPI("A", []api.Record{
			{Data: "192.0.2.1", TTL: 3600}, {Data: "192.0.2.2", TTL: 600}, {Data: "192.0.2.3", TTL: 3600},
		})
		if !reflect.DeepEqual(ttls, []int64{600, 3600}) {
			t.Errorf("ttls = %v, want [600 3600]", ttls)
		}
	})

	t.Run("records that are equal after conversion are returned once", func(t *testing.T) {
		got, _ := fromAPI("AAAA", []api.Record{{Data: "2001:db8::1", TTL: 600}, {Data: "2001:DB8::1", TTL: 600}})
		if len(got) != 1 {
			t.Errorf("got %d records, want 1: %v", len(got), got)
		}
	})
}

// GoDaddy refuses a CAA record without "flags", so flags 0 must be sent.
func TestToAPISendsZeroValues(t *testing.T) {
	g := group{Type: "CAA", TTL: 3600, Records: []record{{Data: "letsencrypt.org", Flags: num(0), Tag: str("issue")}}}
	body, err := json.Marshal(toAPI(g))
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"data":"letsencrypt.org","ttl":3600,"flags":0,"tag":"issue"}]`
	if string(body) != want {
		t.Errorf("body = %s\nwant   %s", body, want)
	}
}

func TestToAPILeavesOutUnusedFields(t *testing.T) {
	g := group{Type: "A", TTL: 600, Records: []record{{Data: "192.0.2.1"}}}
	body, _ := json.Marshal(toAPI(g))
	if want := `[{"data":"192.0.2.1","ttl":600}]`; string(body) != want {
		t.Errorf("body = %s\nwant   %s", body, want)
	}
}

func TestSameRecordsIgnoresOrder(t *testing.T) {
	a := []record{{Data: "mx1.example.net", Priority: num(10)}, {Data: "mx2.example.net", Priority: num(20)}}
	b := []record{{Data: "mx2.example.net", Priority: num(20)}, {Data: "mx1.example.net", Priority: num(10)}}
	if !sameRecords(a, b) {
		t.Error("same records in another order compared as different")
	}
	b[0].Priority = num(30)
	if sameRecords(a, b) {
		t.Error("records with a different priority compared as equal")
	}
}

func TestGroupIDs(t *testing.T) {
	g := group{Domain: "example.org", Type: "MX", Name: "@"}
	if g.id() != "example.org/MX/@" || g.importID() != "example.org/MX/@" {
		t.Errorf("id = %q, importID = %q", g.id(), g.importID())
	}
	g.Customer = "1234"
	if g.id() != "example.org/MX/@" || g.importID() != "1234/example.org/MX/@" {
		t.Errorf("with customer: id = %q, importID = %q", g.id(), g.importID())
	}
	other := group{Customer: "1234", Domain: "Example.ORG", Type: "MX", Name: "@"}
	if g.lockKey() != other.lockKey() {
		t.Errorf("lock keys differ for two spellings of one group: %q and %q", g.lockKey(), other.lockKey())
	}
}
