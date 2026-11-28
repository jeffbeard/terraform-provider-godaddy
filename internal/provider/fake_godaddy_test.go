package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

const fakeDomain = "example.org"

// fakeReply is a canned answer to one request.
type fakeReply struct {
	status int
	body   string
	// apply makes the fake carry out the request before it answers with
	// status and body. It models a write that worked but reported failure.
	apply bool
}

// fakeGoDaddy is a small GoDaddy: one domain, its records and nameservers.
// It behaves as the probes in docs/godaddy-api-behaviour.md found.
//
// It also polices the resource. A test names the groups its resources own;
// a write to any other path, or a read the design does not allow, is
// recorded as a violation, and check fails the test for each one.
type fakeGoDaddy struct {
	URL string

	mu          sync.Mutex
	zone        map[string][]api.Record // "TYPE/name" to records
	nameservers []string
	// A nameserver change is accepted at once and shown by reads later
	// (probe P6). pending holds an accepted change; it replaces nameservers
	// after staleReads more reads of the domain. lag is the staleReads a new
	// change starts with.
	pending         []string
	staleReads      int
	lag             int
	ownsNameservers bool            // the test's resource may change the nameservers
	owned           map[string]bool // "TYPE/name" the test's resources may touch
	bystanders      map[string][]api.Record
	replies         map[string][]fakeReply // "METHOD path" to queued replies
	pageSize        int                    // overrides the limit parameter when above zero
	requests        []string               // "METHOD path?query"
	bodies          []string               // parallel to requests
	shopperIDs      []string               // parallel to requests
	violations      []string

	// before is called for every request before it is handled, outside the
	// lock. A test uses it to hold a request while something else happens.
	before func(method, path string)
}

// newFakeGoDaddy starts a fake whose zone already holds records that no test
// resource owns. owned lists the "TYPE/name" groups the test will manage.
func newFakeGoDaddy(t *testing.T, owned ...string) *fakeGoDaddy {
	t.Helper()
	f := &fakeGoDaddy{
		zone:        map[string][]api.Record{},
		nameservers: []string{"NS01.DOMAINCONTROL.COM", "ns02.domaincontrol.com"},
		owned:       map[string]bool{},
		replies:     map[string][]fakeReply{},
	}
	for _, key := range owned {
		f.owned[key] = true
	}
	// Records a resource must never touch. They share types and names with
	// what the tests manage, so a write that is too wide would hit them.
	f.set("A", "@", api.Record{Data: "198.51.100.1", TTL: 600})
	f.set("A", "bystander", api.Record{Data: "198.51.100.2", TTL: 3600})
	f.set("AAAA", "bystander", api.Record{Data: "2001:db8::ffff", TTL: 3600})
	f.set("CNAME", "_domainconnect", api.Record{Data: "_domainconnect.gd.domaincontrol.com", TTL: 3600})
	f.set("MX", "bystander", api.Record{Data: "mx.bystander.example", TTL: 3600, Priority: apiInt(5)})
	f.set("TXT", "bystander", api.Record{Data: "do not touch", TTL: 3600})
	f.set("CAA", "bystander", api.Record{Data: "bystander.example", TTL: 3600, Flags: apiInt(0), Tag: "issue"})
	f.set("SRV", "bystander", api.Record{Data: "srv.bystander.example", TTL: 3600, Priority: apiInt(1), Weight: apiInt(1), Port: apiInt(443), Service: "_https", Protocol: "_tcp"})
	f.bystanders = f.snapshot()
	for key := range f.bystanders {
		if f.owned[key] {
			t.Fatalf("test owns %s, which is one of the fake's bystander groups", key)
		}
	}

	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// client returns an API client for the fake, without the one-second throttle.
func (f *fakeGoDaddy) client(t *testing.T) *api.Client {
	t.Helper()
	c, err := api.NewClient(f.URL, api.Credentials{Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	return c.Unthrottled()
}

// set replaces a group in the zone. No records removes the group.
func (f *fakeGoDaddy) set(recordType, name string, records ...api.Record) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setLocked(recordType, name, records)
}

func (f *fakeGoDaddy) setLocked(recordType, name string, records []api.Record) {
	key := recordType + "/" + name
	if len(records) == 0 {
		delete(f.zone, key)
		return
	}
	stored := make([]api.Record, len(records))
	for i, r := range records {
		r.Type, r.Name = recordType, name
		stored[i] = r
	}
	f.zone[key] = stored
}

// get returns a copy of a group.
func (f *fakeGoDaddy) get(recordType, name string) []api.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]api.Record(nil), f.zone[recordType+"/"+name]...)
}

// reply queues canned answers for "METHOD path". Each is used once, in order.
func (f *fakeGoDaddy) reply(key string, replies ...fakeReply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[key] = append(f.replies[key], replies...)
}

func (f *fakeGoDaddy) snapshot() map[string][]api.Record {
	out := map[string][]api.Record{}
	for key, records := range f.zone {
		if !f.owned[key] {
			out[key] = append([]api.Record(nil), records...)
		}
	}
	return out
}

// log returns the requests received so far.
func (f *fakeGoDaddy) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// count returns how many requests were sent to key, a "METHOD path" string.
// The query string is ignored.
func (f *fakeGoDaddy) count(key string) int {
	n := 0
	for _, r := range f.log() {
		if r == key || strings.HasPrefix(r, key+"?") {
			n++
		}
	}
	return n
}

// check fails the test if the resource sent a request the design does not
// allow, or if any record it does not own has changed.
func (f *fakeGoDaddy) check(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.violations {
		t.Errorf("request outside the resource's scope: %s", v)
	}
	if now := f.snapshot(); !reflect.DeepEqual(now, f.bystanders) {
		t.Errorf("records the test does not own have changed\n got: %v\nwant: %v", now, f.bystanders)
	}
}

func problemJSON(code, message string) string {
	body, _ := json.Marshal(map[string]string{"code": code, "message": message})
	return string(body)
}

func (f *fakeGoDaddy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if f.before != nil {
		f.before(r.Method, r.URL.Path)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	f.bodies = append(f.bodies, string(body))
	f.shopperIDs = append(f.shopperIDs, r.Header.Get("X-Shopper-Id"))

	var canned *fakeReply
	key := r.Method + " " + r.URL.Path
	if queue := f.replies[key]; len(queue) > 0 {
		canned = &queue[0]
		f.replies[key] = queue[1:]
	}

	status, answer := f.handle(r, body, canned == nil || canned.apply)
	if canned != nil {
		status, answer = canned.status, canned.body
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, answer)
}

// handle polices one request and returns the answer GoDaddy would give.
// When apply is false a write is policed but not carried out.
func (f *fakeGoDaddy) handle(r *http.Request, body []byte, apply bool) (int, string) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/domains/"), "/")
	if !strings.HasPrefix(r.URL.Path, "/v1/domains/") || parts[0] == "" {
		f.violations = append(f.violations, r.Method+" "+r.URL.RequestURI())
		return http.StatusNotFound, problemJSON("NOT_FOUND", "no such path")
	}
	if parts[0] != fakeDomain {
		return http.StatusNotFound, problemJSON("UNKNOWN_DOMAIN", "The given domain is not registered, or does not have a zone file")
	}

	switch {
	// GET /v1/domains/{domain}
	case len(parts) == 1 && r.Method == http.MethodGet:
		if f.pending != nil {
			if f.staleReads == 0 {
				f.nameservers, f.pending = f.pending, nil
			} else {
				f.staleReads--
			}
		}
		answer, _ := json.Marshal(map[string]interface{}{"domain": fakeDomain, "nameServers": f.nameservers})
		return http.StatusOK, string(answer)

	// PATCH /v1/domains/{domain}
	case len(parts) == 1 && r.Method == http.MethodPatch:
		if !f.ownsNameservers {
			f.violations = append(f.violations, r.Method+" "+r.URL.Path)
		}
		var change struct {
			NameServers []string `json:"nameServers"`
		}
		if err := json.Unmarshal(body, &change); err != nil {
			return http.StatusUnprocessableEntity, problemJSON("INVALID_BODY", "Request body doesn't fulfill schema")
		}
		if len(change.NameServers) < 2 {
			return http.StatusUnprocessableEntity, problemJSON("MISSING_NAME_SERVER", "At least two NS records must be specified in the request body")
		}
		if apply {
			// GoDaddy does not keep the case or the order it was sent.
			stored := make([]string, len(change.NameServers))
			for i, ns := range change.NameServers {
				stored[len(stored)-1-i] = strings.ToUpper(ns)
			}
			f.pending, f.staleReads = stored, f.lag
		}
		return http.StatusNoContent, ""

	// GET /v1/domains/{domain}/records?limit=&offset=
	case len(parts) == 2 && parts[1] == "records" && r.Method == http.MethodGet:
		ownsSRV := false
		for key := range f.owned {
			ownsSRV = ownsSRV || strings.HasPrefix(key, "SRV/")
		}
		if !ownsSRV {
			f.violations = append(f.violations, "whole-zone list read for a group that is not SRV: "+r.URL.RequestURI())
		}
		return http.StatusOK, f.zonePage(r)

	// /v1/domains/{domain}/records/{type}/{name}
	case len(parts) == 4 && parts[1] == "records":
		recordType, name := parts[2], parts[3]
		key := recordType + "/" + name
		if !f.owned[key] {
			f.violations = append(f.violations, r.Method+" "+r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			if recordType == api.SRVType {
				// GoDaddy answers a per-name SRV read with an empty array
				// even when records exist (probe P14).
				return http.StatusOK, "[]"
			}
			records := f.zone[key]
			if records == nil {
				records = []api.Record{}
			}
			answer, _ := json.Marshal(records)
			return http.StatusOK, string(answer)
		case http.MethodPut:
			var records []api.Record
			if err := json.Unmarshal(body, &records); err != nil || len(records) == 0 {
				return http.StatusUnprocessableEntity, problemJSON("INVALID_BODY", "Request body doesn't fulfill schema")
			}
			if apply {
				f.setLocked(recordType, name, records)
			}
			return http.StatusOK, ""
		case http.MethodDelete:
			if _, ok := f.zone[key]; !ok {
				return http.StatusNotFound, problemJSON("RECORD_NOT_FOUND", "Record does not exist")
			}
			if apply {
				delete(f.zone, key)
			}
			return http.StatusNoContent, ""
		}
	}

	f.violations = append(f.violations, r.Method+" "+r.URL.RequestURI())
	return http.StatusNotFound, problemJSON("NOT_FOUND", "no such path")
}

// zonePage answers the whole-zone list. GoDaddy's offset is a page number
// that starts at 1 (probe P7).
func (f *fakeGoDaddy) zonePage(r *http.Request) string {
	keys := make([]string, 0, len(f.zone))
	for key := range f.zone {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var all []api.Record
	for _, key := range keys {
		all = append(all, f.zone[key]...)
	}

	size, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if f.pageSize > 0 {
		size = f.pageSize
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if size <= 0 || page <= 0 {
		return problemJSON("INVALID_VALUE", fmt.Sprintf("limit=%d offset=%d", size, page))
	}
	start := (page - 1) * size
	if start >= len(all) {
		return "[]"
	}
	end := start + size
	if end > len(all) {
		end = len(all)
	}
	answer, _ := json.Marshal(all[start:end])
	return string(answer)
}
