package provider

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// minTTL is GoDaddy's minimum (probe P3).
const minTTL = 600

// maxNameLength is the longest DNS name, in characters, without the root dot.
const maxNameLength = 253

// problem is one thing wrong with a configuration. Attr is the top-level
// attribute or block it is reported against.
type problem struct {
	Attr    string
	Summary string
	Detail  string
}

// unknowns says which values of a configuration are not known yet. That
// happens at validate and plan time when a value comes from another resource
// that has not been created. An unknown value is skipped; everything that is
// known is still checked, so one unknown value does not hide other mistakes.
type unknowns struct {
	domain  bool
	kind    bool // the record type
	name    bool
	ttl     bool
	records bool // the whole record set

	// fields holds, for each record, the names of its unknown fields. It is
	// nil, or parallel to group.Records.
	fields []map[string]bool
}

// any reports whether anything is unknown.
func (u unknowns) any() bool {
	if u.domain || u.kind || u.name || u.ttl || u.records {
		return true
	}
	for _, f := range u.fields {
		if len(f) > 0 {
			return true
		}
	}
	return false
}

// field reports whether a field of record i is unknown.
func (u unknowns) field(i int, name string) bool {
	return i < len(u.fields) && u.fields[i][name]
}

// validateGroup checks everything about a group that can be checked without
// asking GoDaddy. It runs before every write, when every value is known.
func validateGroup(g group) []problem {
	return validateKnown(g, unknowns{})
}

// validateKnown checks every known value of a group. It runs at validate
// and plan time. An unknown value in g holds its zero value and is named in u.
func validateKnown(g group, u unknowns) []problem {
	var problems []problem
	if !u.domain {
		if detail := domainProblem(g.Domain); detail != "" {
			problems = append(problems, problem{"domain", "Invalid domain", detail})
		}
	}
	if !u.kind {
		if detail := typeProblem(g.Type); detail != "" {
			problems = append(problems, problem{"type", "Unsupported record type", detail})
		}
	}
	if !u.name {
		if detail := nameProblem(g.Name, g.Domain); detail != "" {
			problems = append(problems, problem{"name", "Invalid record name", detail})
		} else if !u.kind {
			if detail := typedNameProblem(g.Type, g.Name); detail != "" {
				problems = append(problems, problem{"name", "Invalid record name", detail})
			}
		}
	}
	if !u.ttl && g.TTL < minTTL {
		problems = append(problems, problem{"ttl", "TTL is too low",
			fmt.Sprintf("ttl is %d. GoDaddy's minimum is %d.", g.TTL, minTTL)})
	}
	if _, supported := typeFields[g.Type]; u.kind || u.records || !supported {
		// The records cannot be checked without knowing which fields the
		// type uses. An unsupported type has been reported above.
		return problems
	}
	return append(problems, validateRecords(g, u)...)
}

// customerProblem checks a customer that is set. It must be usable as the
// first part of an import ID.
func customerProblem(customer string) string {
	switch {
	case customer == "":
		return "customer is empty. Remove it, or set it to the shopper ID."
	case strings.TrimSpace(customer) != customer:
		return fmt.Sprintf("customer %q has a space at the start or the end.", customer)
	case strings.Contains(customer, "/"):
		return fmt.Sprintf("customer %q contains \"/\", which is what separates the parts of an import ID.", customer)
	}
	return ""
}

// validateIdentity checks the three attributes that say which group a
// resource manages. Import uses it on the parts of an import ID.
func validateIdentity(domain, recordType, name string) []problem {
	var problems []problem
	if detail := domainProblem(domain); detail != "" {
		problems = append(problems, problem{"domain", "Invalid domain", detail})
	}
	if detail := typeProblem(recordType); detail != "" {
		problems = append(problems, problem{"type", "Unsupported record type", detail})
	}
	if detail := nameProblem(name, domain); detail != "" {
		problems = append(problems, problem{"name", "Invalid record name", detail})
	} else if detail := typedNameProblem(recordType, name); detail != "" {
		problems = append(problems, problem{"name", "Invalid record name", detail})
	}
	return problems
}

// typedNameProblem checks the rules a name has to meet for one record type.
// It depends only on the type and the name, so import can apply it to an
// import ID, which has no records.
func typedNameProblem(recordType, name string) string {
	switch recordType {
	case api.CNameType:
		if name == "@" {
			return "A CNAME cannot be at \"@\", the domain itself."
		}
	case api.SRVType:
		labels := strings.Split(name, ".")
		if len(labels) >= 2 && strings.HasPrefix(labels[0], "_") && strings.HasPrefix(labels[1], "_") {
			return fmt.Sprintf("name %q starts with a service and a protocol. GoDaddy keeps those in their own fields: put %q in service and %q in protocol, and set name to what is left, or to \"@\".",
				name, labels[0], labels[1])
		}
	}
	return ""
}

func supportedTypes() string {
	types := make([]string, 0, len(typeFields))
	for t := range typeFields {
		types = append(types, t)
	}
	sort.Strings(types)
	return strings.Join(types, ", ")
}

func typeProblem(recordType string) string {
	if _, ok := typeFields[recordType]; ok {
		return ""
	}
	if recordType == api.NSType || recordType == api.SOAType {
		return fmt.Sprintf("%s records are not managed by godaddy_dns_record. GoDaddy has no call that deletes them by name, so such a group could be created but never destroyed.", recordType)
	}
	if _, ok := typeFields[strings.ToUpper(recordType)]; ok {
		return fmt.Sprintf("type is %q. Write it in upper case, as %q.", recordType, strings.ToUpper(recordType))
	}
	return fmt.Sprintf("type is %q. Supported types are %s.", recordType, supportedTypes())
}

// labelProblem checks one label of a DNS name: 1 to 63 lower-case letters,
// digits, hyphens and underscores. Underscores are ordinary: _dmarc and
// _domainconnect are real names.
func labelProblem(label string) string {
	if label == "" {
		return "it has an empty label"
	}
	if len(label) > 63 {
		return fmt.Sprintf("the label %q is longer than 63 characters", label)
	}
	for _, c := range label {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return fmt.Sprintf("the label %q has a character that is not a lower-case letter, a digit, a hyphen or an underscore", label)
		}
	}
	return ""
}

// hostProblem checks a hostname in canonical form.
func hostProblem(host string) string {
	if host == "" {
		return "it is empty"
	}
	if canonical := canonicalHost(host); canonical == "" {
		return "it is only dots. Use \"@\" for the domain itself."
	} else if canonical != host {
		return fmt.Sprintf("it is not in canonical form. Write it in lower case with no trailing dot, as %q.", canonical)
	}
	if len(host) > maxNameLength {
		return fmt.Sprintf("it is longer than %d characters", maxNameLength)
	}
	for _, label := range strings.Split(host, ".") {
		if detail := labelProblem(label); detail != "" {
			return detail
		}
	}
	return ""
}

func domainProblem(domain string) string {
	if detail := hostProblem(domain); detail != "" {
		return fmt.Sprintf("domain %q is not valid: %s", domain, detail)
	}
	if !strings.Contains(domain, ".") {
		return fmt.Sprintf("domain %q is not valid: it must be a registered domain name such as example.org", domain)
	}
	return ""
}

func nameProblem(name, domain string) string {
	if name == "@" {
		return ""
	}
	if name == "" {
		return "name is empty. Use \"@\" for the domain itself."
	}
	if canonical := canonicalHost(name); canonical == "" {
		return fmt.Sprintf("name %q is not valid. Use \"@\" for the domain itself.", name)
	} else if canonical != name {
		return fmt.Sprintf("name %q is not in canonical form. Write it in lower case with no trailing dot, as %q.", name, canonical)
	}
	labels := strings.Split(name, ".")
	if labels[0] == "*" {
		labels = labels[1:]
	}
	for _, label := range labels {
		if detail := labelProblem(label); detail != "" {
			return fmt.Sprintf("name %q is not valid: %s. A name is relative to the domain; only its first label may be \"*\".", name, detail)
		}
	}
	if len(name)+1+len(domain) > maxNameLength {
		return fmt.Sprintf("name %q joined to %q is longer than %d characters", name, domain, maxNameLength)
	}
	return ""
}

// hostDataProblem checks data that is a hostname. "@" means the domain
// itself; GoDaddy accepts and returns it (probe P4).
func hostDataProblem(data string) string {
	if data == "@" {
		return ""
	}
	return hostProblem(data)
}

func validateRecords(g group, u unknowns) []problem {
	var problems []problem
	add := func(attr, summary, format string, args ...interface{}) {
		problems = append(problems, problem{attr, summary, fmt.Sprintf(format, args...)})
	}

	if len(g.Records) == 0 {
		add("record", "No records", "A godaddy_dns_record needs at least one record block. To remove the group, remove the resource.")
		return problems
	}

	seen := map[string]bool{}
	for i, r := range g.Records {
		if i < len(u.fields) && len(u.fields[i]) > 0 {
			continue
		}
		if seen[r.String()] {
			add("record", "Duplicate record", "Two record blocks are identical: %s", r)
		}
		seen[r.String()] = true
	}

	if g.Type == api.CNameType && len(g.Records) != 1 {
		add("record", "Too many records", "A CNAME group has exactly one record; this one has %d.", len(g.Records))
	}

	used := map[string]bool{}
	for _, f := range typeFields[g.Type] {
		used[f] = true
	}
	for i, r := range g.Records {
		set := map[string]bool{
			"priority": r.Priority != nil, "weight": r.Weight != nil, "port": r.Port != nil,
			"service": r.Service != nil, "protocol": r.Protocol != nil,
			"flags": r.Flags != nil, "tag": r.Tag != nil,
		}
		for _, f := range []string{"priority", "weight", "port", "service", "protocol", "flags", "tag"} {
			switch {
			case u.field(i, f):
				// Not known yet, so it may or may not end up set.
			case used[f] && !set[f]:
				add("record", "Missing record field", "%s is required for %s records. Record: %s", f, g.Type, r)
			case !used[f] && set[f]:
				add("record", "Record field not used by this type", "%s is not used by %s records. Remove it. Record: %s", f, g.Type, r)
			}
		}

		inRange := func(name string, v *int64, low, high int64) {
			if v != nil && used[name] && (*v < low || *v > high) {
				add("record", "Record field out of range", "%s is %d. It must be between %d and %d. Record: %s", name, *v, low, high, r)
			}
		}
		inRange("priority", r.Priority, 0, 65535)
		inRange("weight", r.Weight, 0, 65535)
		inRange("port", r.Port, 1, 65535)
		inRange("flags", r.Flags, 0, 255)

		// Fields that are checked whether or not data is known.
		switch g.Type {
		case api.SRVType:
			for name, v := range map[string]*string{"service": r.Service, "protocol": r.Protocol} {
				if v == nil {
					continue
				}
				if !strings.HasPrefix(*v, "_") || strings.Contains(*v, ".") || labelProblem(*v) != "" {
					add("record", "Invalid record field", "%s %q must be one lower-case label that starts with an underscore, such as \"_sip\" or \"_tcp\".", name, *v)
				}
			}
			if r.Service != nil && r.Protocol != nil && !u.name && !u.domain {
				length := len(*r.Service) + 1 + len(*r.Protocol) + 1 + len(g.Domain)
				if g.Name != "@" {
					length += len(g.Name) + 1
				}
				if length > maxNameLength {
					add("record", "Record name too long", "The service, protocol, name and domain together are longer than %d characters. Record: %s", maxNameLength, r)
				}
			}
		case api.CAAType:
			if r.Tag != nil && !isLowerAlphanumeric(*r.Tag) {
				add("record", "Invalid record field", "tag %q must be lower-case letters and digits, such as \"issue\" or \"issuewild\".", *r.Tag)
			}
		}

		if u.field(i, "data") {
			continue
		}
		if r.Data == "" {
			add("record", "Empty record data", "data must not be empty.")
			continue
		}
		switch g.Type {
		case api.AType:
			addr, err := netip.ParseAddr(r.Data)
			if err != nil || !addr.Is4() {
				add("record", "Invalid record data", "data %q is not an IPv4 address.", r.Data)
			}
		case api.AAAAType:
			canonical, ok := canonicalIPv6(r.Data)
			switch {
			case !ok:
				add("record", "Invalid record data", "data %q is not an IPv6 address.", r.Data)
			case canonical != r.Data:
				add("record", "Record data is not in canonical form", "data %q must be written in its shortest form, in lower case, as %q.", r.Data, canonical)
			}
		case api.CNameType, api.MXType, api.SRVType:
			if detail := hostDataProblem(r.Data); detail != "" {
				add("record", "Invalid record data", "data %q is not a valid hostname: %s", r.Data, detail)
			}
		case api.CAAType:
			if len(r.Data) >= 2 && strings.HasPrefix(r.Data, "\"") && strings.HasSuffix(r.Data, "\"") {
				add("record", "Invalid record data", "data %s is wrapped in double quotes. For CAA, data holds the value alone, with no quotes.", r.Data)
			}
		}
	}
	return problems
}

func isLowerAlphanumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
