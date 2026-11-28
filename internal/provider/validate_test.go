package provider

import (
	"strings"
	"testing"
)

// valid returns a group that passes validation, for a test to break in one way.
func validGroup(recordType string) group {
	g := group{Domain: "example.org", Type: recordType, Name: "www", TTL: 3600}
	switch recordType {
	case "A":
		g.Records = []record{{Data: "192.0.2.1"}}
	case "AAAA":
		g.Records = []record{{Data: "2001:db8::1"}}
	case "CNAME":
		g.Records = []record{{Data: "target.example.net"}}
	case "MX":
		g.Name = "@"
		g.Records = []record{{Data: "mx1.example.net", Priority: num(10)}}
	case "TXT":
		g.Records = []record{{Data: "v=spf1 -all"}}
	case "SRV":
		g.Name = "@"
		g.Records = []record{{Data: "sip.example.net", Priority: num(1), Weight: num(0), Port: num(5060), Service: str("_sip"), Protocol: str("_tcp")}}
	case "CAA":
		g.Name = "@"
		g.Records = []record{{Data: "letsencrypt.org", Flags: num(0), Tag: str("issue")}}
	}
	return g
}

func TestValidGroupsPass(t *testing.T) {
	for recordType := range typeFields {
		if problems := validateGroup(validGroup(recordType)); len(problems) != 0 {
			t.Errorf("%s: a valid group was rejected: %+v", recordType, problems)
		}
	}
}

func TestValidateGroup(t *testing.T) {
	cases := []struct {
		name   string
		base   string // record type of the valid group to start from
		change func(*group)
		attr   string // attribute the problem must be reported on; "" means no problem
		want   string // text the detail must contain
	}{
		// type
		{"NS is refused", "A", func(g *group) { g.Type = "NS" }, "type", "NS records are not managed"},
		{"SOA is refused", "A", func(g *group) { g.Type = "SOA" }, "type", "SOA records are not managed"},
		{"lower-case type shows the upper-case form", "A", func(g *group) { g.Type = "mx" }, "type", `as "MX"`},
		{"unknown type lists the supported ones", "A", func(g *group) { g.Type = "PTR" }, "type", "A, AAAA, CAA, CNAME, MX, SRV, TXT"},

		// domain
		{"upper-case domain shows the canonical form", "A", func(g *group) { g.Domain = "Example.org" }, "domain", `as "example.org"`},
		{"domain with a trailing dot", "A", func(g *group) { g.Domain = "example.org." }, "domain", `as "example.org"`},
		{"domain with one label", "A", func(g *group) { g.Domain = "localhost" }, "domain", "registered domain name"},

		// name
		{"apex", "A", func(g *group) { g.Name = "@" }, "", ""},
		{"wildcard", "A", func(g *group) { g.Name = "*" }, "", ""},
		{"wildcard under a name", "A", func(g *group) { g.Name = "*.sub" }, "", ""},
		{"underscore label", "TXT", func(g *group) { g.Name = "_dmarc" }, "", ""},
		{"underscore label under a name", "TXT", func(g *group) { g.Name = "selector._domainkey" }, "", ""},
		{"upper-case name shows the canonical form", "A", func(g *group) { g.Name = "WWW" }, "name", `as "www"`},
		{"name with a trailing dot", "A", func(g *group) { g.Name = "www." }, "name", `as "www"`},
		{"empty name", "A", func(g *group) { g.Name = "" }, "name", `Use "@"`},
		{"name that is only a dot", "A", func(g *group) { g.Name = "." }, "name", `Use "@"`},
		{"name with two trailing dots", "A", func(g *group) { g.Name = "www.." }, "name", `as "www"`},
		{"wildcard that is not the first label", "A", func(g *group) { g.Name = "a.*" }, "name", "only its first label"},
		{"name with a space", "A", func(g *group) { g.Name = "a b" }, "name", "not a lower-case letter"},
		{"label over 63 characters", "A", func(g *group) { g.Name = strings.Repeat("a", 64) }, "name", "longer than 63"},
		{"name and domain over 253 characters", "A", func(g *group) {
			g.Name = strings.Repeat(strings.Repeat("a", 60)+".", 4) + "a"
		}, "name", "longer than 253"},

		// ttl
		{"ttl at the minimum", "A", func(g *group) { g.TTL = 600 }, "", ""},
		{"ttl below the minimum", "A", func(g *group) { g.TTL = 599 }, "ttl", "minimum is 600"},

		// records, any type
		{"no records", "A", func(g *group) { g.Records = nil }, "record", "at least one record block"},
		{"two identical records", "A", func(g *group) { g.Records = append(g.Records, g.Records[0]) }, "record", "identical"},
		{"empty data", "TXT", func(g *group) { g.Records[0].Data = "" }, "record", "must not be empty"},
		{"a field the type does not use", "A", func(g *group) { g.Records[0].Priority = num(10) }, "record", "priority is not used by A records"},
		{"flags on a type that does not use it", "MX", func(g *group) { g.Records[0].Flags = num(0) }, "record", "flags is not used by MX records"},
		{"tag on a type that does not use it", "TXT", func(g *group) { g.Records[0].Tag = str("issue") }, "record", "tag is not used by TXT records"},

		// A and AAAA
		{"A with an IPv6 address", "A", func(g *group) { g.Records[0].Data = "2001:db8::1" }, "record", "not an IPv4 address"},
		{"A with a hostname", "A", func(g *group) { g.Records[0].Data = "host.example.net" }, "record", "not an IPv4 address"},
		{"AAAA with an IPv4 address", "AAAA", func(g *group) { g.Records[0].Data = "192.0.2.1" }, "record", "not an IPv6 address"},
		{"AAAA in long form shows the short form", "AAAA", func(g *group) {
			g.Records[0].Data = "2001:0db8:0000:0000:0000:0000:0000:0001"
		}, "record", `as "2001:db8::1"`},
		{"AAAA in upper case shows the lower-case form", "AAAA", func(g *group) { g.Records[0].Data = "2001:DB8::1" }, "record", `as "2001:db8::1"`},

		// CNAME
		{"CNAME to the apex", "CNAME", func(g *group) { g.Records[0].Data = "@" }, "", ""},
		{"CNAME to a name with an underscore label", "CNAME", func(g *group) {
			g.Name = "_domainconnect"
			g.Records[0].Data = "_domainconnect.gd.domaincontrol.com"
		}, "", ""},
		{"CNAME at the apex", "CNAME", func(g *group) { g.Name = "@" }, "name", "cannot be at"},
		{"CNAME with two records", "CNAME", func(g *group) {
			g.Records = append(g.Records, record{Data: "other.example.net"})
		}, "record", "exactly one record"},
		{"CNAME with a trailing dot shows the canonical form", "CNAME", func(g *group) {
			g.Records[0].Data = "target.example.net."
		}, "record", `as "target.example.net"`},
		{"CNAME to a single dot", "CNAME", func(g *group) { g.Records[0].Data = "." }, "record", `Use "@"`},
		{"CNAME in upper case shows the canonical form", "CNAME", func(g *group) {
			g.Records[0].Data = "Target.example.net"
		}, "record", `as "target.example.net"`},

		// MX
		{"MX to the apex", "MX", func(g *group) { g.Records[0].Data = "@" }, "", ""},
		{"MX with priority zero", "MX", func(g *group) { g.Records[0].Priority = num(0) }, "", ""},
		{"MX without priority", "MX", func(g *group) { g.Records[0].Priority = nil }, "record", "priority is required for MX records"},
		{"MX with priority out of range", "MX", func(g *group) { g.Records[0].Priority = num(65536) }, "record", "between 0 and 65535"},
		{"MX to an address-like name with a space", "MX", func(g *group) { g.Records[0].Data = "mx 1" }, "record", "not a valid hostname"},

		// SRV
		{"SRV at a host name", "SRV", func(g *group) { g.Name = "host" }, "", ""},
		{"SRV to the apex", "SRV", func(g *group) { g.Records[0].Data = "@" }, "", ""},
		{"SRV without port", "SRV", func(g *group) { g.Records[0].Port = nil }, "record", "port is required for SRV records"},
		{"SRV without service", "SRV", func(g *group) { g.Records[0].Service = nil }, "record", "service is required for SRV records"},
		{"SRV with port zero", "SRV", func(g *group) { g.Records[0].Port = num(0) }, "record", "between 1 and 65535"},
		{"SRV with weight out of range", "SRV", func(g *group) { g.Records[0].Weight = num(-1) }, "record", "between 0 and 65535"},
		{"SRV service without an underscore", "SRV", func(g *group) { g.Records[0].Service = str("sip") }, "record", "starts with an underscore"},
		{"SRV protocol in upper case", "SRV", func(g *group) { g.Records[0].Protocol = str("_TCP") }, "record", "starts with an underscore"},
		{"SRV service with two labels", "SRV", func(g *group) { g.Records[0].Service = str("_sip._tcp") }, "record", "one lower-case label"},
		{"SRV name that is a service and a protocol", "SRV", func(g *group) { g.Name = "_sip._tcp" }, "name", "their own fields"},
		{"SRV name that starts with a service and a protocol", "SRV", func(g *group) { g.Name = "_sip._tcp.host" }, "name", "their own fields"},

		// CAA
		{"CAA with flags 128", "CAA", func(g *group) { g.Records[0].Flags = num(128) }, "", ""},
		{"CAA with a tag outside the usual two", "CAA", func(g *group) { g.Records[0].Tag = str("iodef") }, "", ""},
		{"CAA without flags", "CAA", func(g *group) { g.Records[0].Flags = nil }, "record", "flags is required for CAA records"},
		{"CAA without tag", "CAA", func(g *group) { g.Records[0].Tag = nil }, "record", "tag is required for CAA records"},
		{"CAA with flags out of range", "CAA", func(g *group) { g.Records[0].Flags = num(256) }, "record", "between 0 and 255"},
		{"CAA with an upper-case tag", "CAA", func(g *group) { g.Records[0].Tag = str("Issue") }, "record", "lower-case letters and digits"},
		{"CAA with quoted data", "CAA", func(g *group) { g.Records[0].Data = `"letsencrypt.org"` }, "record", "wrapped in double quotes"},

		// TXT
		{"TXT of 600 characters", "TXT", func(g *group) { g.Records[0].Data = strings.Repeat("x", 600) }, "", ""},
		{"TXT with quotes and upper case is left alone", "TXT", func(g *group) { g.Records[0].Data = `"V=spf1 -ALL"` }, "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := validGroup(tc.base)
			g.Records = append([]record(nil), g.Records...)
			tc.change(&g)
			problems := validateGroup(g)

			if tc.attr == "" {
				if len(problems) != 0 {
					t.Fatalf("expected no problem, got %+v", problems)
				}
				return
			}
			for _, p := range problems {
				if p.Attr == tc.attr && strings.Contains(p.Detail, tc.want) {
					return
				}
			}
			t.Fatalf("expected a problem on %q containing %q, got %+v", tc.attr, tc.want, problems)
		})
	}
}

func TestValidateIdentityIsWhatImportChecks(t *testing.T) {
	if problems := validateIdentity("example.org", "MX", "@"); len(problems) != 0 {
		t.Errorf("valid identity rejected: %+v", problems)
	}
	if problems := validateIdentity("Example.org", "NS", "WWW"); len(problems) != 3 {
		t.Errorf("got %d problems, want 3 (domain, type, name): %+v", len(problems), problems)
	}
	// An import ID has no records, so the rules that tie a name to a type
	// have to be checked from the type and name alone.
	for _, id := range [][3]string{{"example.org", "CNAME", "@"}, {"example.org", "SRV", "_sip._tcp"}, {"example.org", "SRV", "_sip._tcp.host"}} {
		problems := validateIdentity(id[0], id[1], id[2])
		if len(problems) != 1 || problems[0].Attr != "name" {
			t.Errorf("%v: got %+v, want one problem on name", id, problems)
		}
	}
	if problems := validateIdentity("example.org", "TXT", "_sip._tcp"); len(problems) != 0 {
		t.Errorf("a TXT record at _sip._tcp was rejected: %+v", problems)
	}
}

// One unknown value must not hide a mistake in a known one. A value is
// unknown at plan time when it comes from a resource that does not exist yet.
func TestValidateKnown(t *testing.T) {
	dataUnknown := unknowns{fields: []map[string]bool{{"data": true}}}
	cases := []struct {
		name   string
		base   string
		change func(*group)
		u      unknowns
		attr   string // "" means no problem
		want   string
	}{
		{"unknown data alone is not a problem", "A", func(g *group) { g.Records[0].Data = "" }, dataUnknown, "", ""},
		{"unknown data does not hide an unsupported type", "A", func(g *group) { g.Type = "NS"; g.Records[0].Data = "" }, dataUnknown, "type", "NS records are not managed"},
		{"unknown data does not hide a bad name", "A", func(g *group) { g.Name = "WWW"; g.Records[0].Data = "" }, dataUnknown, "name", `as "www"`},
		{"unknown data does not hide a low ttl", "A", func(g *group) { g.TTL = 60; g.Records[0].Data = "" }, dataUnknown, "ttl", "minimum is 600"},
		{"unknown data does not hide a missing field", "MX", func(g *group) { g.Records[0].Data = ""; g.Records[0].Priority = nil }, dataUnknown, "record", "priority is required for MX records"},
		{"unknown data does not hide a field the type does not use", "A", func(g *group) { g.Records[0].Data = ""; g.Records[0].Port = num(1) }, dataUnknown, "record", "port is not used by A records"},
		{"an unknown field is not reported as missing", "MX", func(g *group) { g.Records[0].Priority = nil },
			unknowns{fields: []map[string]bool{{"priority": true}}}, "", ""},
		{"an unknown type skips the records", "A", func(g *group) { g.Type = ""; g.Records[0].Priority = num(1) }, unknowns{kind: true}, "", ""},
		{"an unknown type does not hide a bad domain", "A", func(g *group) { g.Type = ""; g.Domain = "Example.org" }, unknowns{kind: true}, "domain", `as "example.org"`},
		{"an unknown record set is not reported as empty", "A", func(g *group) { g.Records = nil }, unknowns{records: true}, "", ""},
		{"an unknown name is not checked", "CNAME", func(g *group) { g.Name = "" }, unknowns{name: true}, "", ""},
		{"an unknown record set does not hide a CNAME at the apex", "CNAME", func(g *group) { g.Name = "@"; g.Records = nil }, unknowns{records: true}, "name", "cannot be at"},
		{"an unknown record set does not hide an SRV name with a service", "SRV", func(g *group) { g.Name = "_sip._tcp"; g.Records = nil }, unknowns{records: true}, "name", "their own fields"},
		{"an unknown type skips the rules that depend on it", "CNAME", func(g *group) { g.Type = ""; g.Name = "@" }, unknowns{kind: true}, "", ""},
		{"an unknown ttl is not checked", "A", func(g *group) { g.TTL = 0 }, unknowns{ttl: true}, "", ""},
		{"an unknown domain is not checked", "A", func(g *group) { g.Domain = "" }, unknowns{domain: true}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := validGroup(tc.base)
			g.Records = append([]record(nil), g.Records...)
			tc.change(&g)
			problems := validateKnown(g, tc.u)
			if tc.attr == "" {
				if len(problems) != 0 {
					t.Fatalf("expected no problem, got %+v", problems)
				}
				return
			}
			for _, p := range problems {
				if p.Attr == tc.attr && strings.Contains(p.Detail, tc.want) {
					return
				}
			}
			t.Fatalf("expected a problem on %q containing %q, got %+v", tc.attr, tc.want, problems)
		})
	}

	if (unknowns{}).any() || (unknowns{fields: []map[string]bool{{}}}).any() {
		t.Error("any() is true when nothing is unknown")
	}
	if !dataUnknown.any() || !(unknowns{ttl: true}).any() {
		t.Error("any() is false when something is unknown")
	}
}

func TestCustomerProblem(t *testing.T) {
	for _, ok := range []string{"1234", "abc-123"} {
		if detail := customerProblem(ok); detail != "" {
			t.Errorf("customer %q was rejected: %s", ok, detail)
		}
	}
	for _, bad := range []string{"", " 1234", "1234 ", "12/34"} {
		if detail := customerProblem(bad); detail == "" {
			t.Errorf("customer %q was accepted", bad)
		}
	}
}
