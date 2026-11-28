package provider

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// group is what one godaddy_dns_record manages: every record of one type at
// one name in one domain.
type group struct {
	Customer string
	Domain   string
	Type     string
	Name     string
	TTL      int64
	Records  []record
}

// record is one value in a group. A nil field is one that is not set. Which
// fields must be set depends on the record type; see typeFields.
type record struct {
	Data     string
	Priority *int64
	Weight   *int64
	Port     *int64
	Service  *string
	Protocol *string
	Flags    *int64
	Tag      *string
}

// typeFields lists, for each supported record type, the fields a record of
// that type has besides data. Each listed field is required and every other
// field is rejected, so configuration and GoDaddy's answer cannot disagree
// about whether a field is set.
var typeFields = map[string][]string{
	api.AType:     nil,
	api.AAAAType:  nil,
	api.CNameType: nil,
	api.TXTType:   nil,
	api.MXType:    {"priority"},
	api.SRVType:   {"priority", "weight", "port", "service", "protocol"},
	api.CAAType:   {"flags", "tag"},
}

// id is the resource ID, and the import ID when no customer is set.
func (g group) id() string { return g.Domain + "/" + g.Type + "/" + g.Name }

// importID is the ID to give `terraform import` for this group.
func (g group) importID() string {
	if g.Customer != "" {
		return g.Customer + "/" + g.id()
	}
	return g.id()
}

// lockKey identifies the group for locking. Domain and name are lower-cased
// so two spellings of one group share a lock.
func (g group) lockKey() string {
	return g.Customer + "/" + strings.ToLower(g.Domain) + "/" + g.Type + "/" + strings.ToLower(g.Name)
}

// String shows a record the way an error message needs it.
func (r record) String() string {
	parts := []string{fmt.Sprintf("data=%q", r.Data)}
	number := func(name string, v *int64) {
		if v != nil {
			parts = append(parts, fmt.Sprintf("%s=%d", name, *v))
		}
	}
	text := func(name string, v *string) {
		if v != nil {
			parts = append(parts, fmt.Sprintf("%s=%q", name, *v))
		}
	}
	number("priority", r.Priority)
	number("weight", r.Weight)
	number("port", r.Port)
	text("service", r.Service)
	text("protocol", r.Protocol)
	number("flags", r.Flags)
	text("tag", r.Tag)
	return strings.Join(parts, " ")
}

// describe lists records one per line, sorted, for a message.
func describe(records []record) string {
	lines := make([]string, len(records))
	for i, r := range records {
		lines[i] = "  " + r.String()
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// sameRecords reports whether a and b hold the same records in any order.
func sameRecords(a, b []record) bool {
	if len(a) != len(b) {
		return false
	}
	keys := func(records []record) []string {
		out := make([]string, len(records))
		for i, r := range records {
			out[i] = r.String()
		}
		sort.Strings(out)
		return out
	}
	ka, kb := keys(a), keys(b)
	for i := range ka {
		if ka[i] != kb[i] {
			return false
		}
	}
	return true
}

// canonicalHost is the form a hostname, a domain or a record name takes in
// configuration and in state: lower case, no trailing dot.
func canonicalHost(s string) string {
	return strings.TrimRight(strings.ToLower(s), ".")
}

// canonicalIPv6 returns the shortest standard text form of an IPv6 address,
// in lower case. ok is false when s is not an IPv6 address.
func canonicalIPv6(s string) (canonical string, ok bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is6() || addr.Zone() != "" {
		return "", false
	}
	return addr.String(), true
}

// canonicalData converts a value GoDaddy returned to canonical form. GoDaddy
// already returns CNAME and MX hostnames in that form; it stores IPv6
// addresses exactly as they were written, so a record made outside Terraform
// in long form is shortened here. TXT and CAA values are never changed.
func canonicalData(recordType, data string) string {
	switch recordType {
	case api.CNameType, api.MXType, api.SRVType:
		return canonicalHost(data)
	case api.AAAAType:
		if canonical, ok := canonicalIPv6(data); ok {
			return canonical
		}
	}
	return data
}

// fromAPI converts the records GoDaddy returned for a group. Fields the
// type does not use are dropped whatever GoDaddy sent. ttls holds each
// distinct TTL found, lowest first; GoDaddy allows the records of one group
// to differ.
func fromAPI(recordType string, returned []api.Record) (records []record, ttls []int64) {
	seenRecord := map[string]bool{}
	seenTTL := map[int64]bool{}
	for _, in := range returned {
		out := record{Data: canonicalData(recordType, in.Data)}
		switch recordType {
		case api.MXType:
			out.Priority = int64Of(in.Priority)
		case api.SRVType:
			out.Priority = int64Of(in.Priority)
			out.Weight = int64Of(in.Weight)
			out.Port = int64Of(in.Port)
			out.Service = stringOf(strings.ToLower(in.Service))
			out.Protocol = stringOf(strings.ToLower(in.Protocol))
		case api.CAAType:
			out.Flags = int64Of(in.Flags)
			out.Tag = stringOf(in.Tag)
		}
		if key := out.String(); !seenRecord[key] {
			seenRecord[key] = true
			records = append(records, out)
		}
		if ttl := int64(in.TTL); !seenTTL[ttl] {
			seenTTL[ttl] = true
			ttls = append(ttls, ttl)
		}
	}
	sort.Slice(ttls, func(i, j int) bool { return ttls[i] < ttls[j] })
	return records, ttls
}

// toAPI builds the body of a write. Every record gets the group's TTL.
func toAPI(g group) []api.Record {
	out := make([]api.Record, len(g.Records))
	for i, r := range g.Records {
		rec := api.Record{
			Data:     r.Data,
			TTL:      int(g.TTL),
			Priority: intOf(r.Priority),
			Weight:   intOf(r.Weight),
			Port:     intOf(r.Port),
			Flags:    intOf(r.Flags),
		}
		if r.Service != nil {
			rec.Service = *r.Service
		}
		if r.Protocol != nil {
			rec.Protocol = *r.Protocol
		}
		if r.Tag != nil {
			rec.Tag = *r.Tag
		}
		out[i] = rec
	}
	return out
}

// int64Of converts a number GoDaddy returned. A field the type uses but
// GoDaddy left out reads as zero.
func int64Of(v *int) *int64 {
	n := int64(0)
	if v != nil {
		n = int64(*v)
	}
	return &n
}

func intOf(v *int64) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func stringOf(s string) *string { return &s }
