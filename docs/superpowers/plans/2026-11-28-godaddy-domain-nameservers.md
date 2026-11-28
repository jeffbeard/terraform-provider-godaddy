# godaddy_domain_nameservers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `godaddy_domain_nameservers`, a resource that sets the nameservers a GoDaddy domain is delegated to, and sends nothing on destroy.

**Architecture:** The resource lives in the terraform-plugin-framework half of the provider (`internal/provider`), beside `godaddy_dns_record`. It is split the same way: `nameservers_ops.go` holds what is done at GoDaddy and is tested directly against the fake server; `domain_nameservers_resource.go` is the Terraform side and is tested through a real Terraform binary. The API calls it needs, `GetNameservers` and `SetNameservers`, already exist in `api/nameservers.go`.

**Tech Stack:** Go, terraform-plugin-framework v1.19.0, terraform-plugin-testing v1.16.0, golangci-lint v2.

**Spec:** `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md`, section "Resource: `godaddy_domain_nameservers`". This is step 6 of its "Order of work".

---

## Read this first

**What the resource does.** GoDaddy has one call that changes a domain's nameservers: `PATCH /v1/domains/{domain}` with `{"nameServers": [...]}`. It answers 204 at once. Its own reads (`GET /v1/domains/{domain}`) go on showing the old nameservers for 10 to 20 seconds. They come back in any case and any order. So the resource reads, writes, then reads every 10 seconds until it sees the change, at most 12 times.

**Why a timeout is a warning and not an error.** Create stores the nameservers it found first in `previous_nameservers`, so that a person can put them back. If create returned an error after GoDaddy accepted the change, Terraform would keep no state. The next apply would create again, find the new nameservers, and store those as the previous ones. The rollback value would be gone. So once the `PATCH` is accepted, nothing is an error.

**Files you must not edit.** `plugin/godaddy/*`, `api/client.go`, `api/domains.go`, `api/types.go`. They are the old resource and are frozen. `gofmt -l .` lists `api/domains.go`; that is known, leave it.

**Rules for this repository.**

- It is public. Do not write a real domain name or the name of a secrets vault into any file. Use `example.org`, `example.net` and `probe-zone.example`.
- Do not push, tag or open a pull request. The user does that.
- Do not run the live test (anything with `TF_ACC=1`). It changes a real domain's delegation. The user runs it.
- `rm` is interactive on this machine. Use `/bin/rm -f`.
- The resource tests need a `terraform` binary on `PATH`. Check with `terraform version`.
- End every commit message with the line `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.

**Departures from the spec.** Each is deliberate. Task 5 writes them into the spec.

| Spec says | This plan does | Why |
|---|---|---|
| Create and update always call `SetNameservers`, then wait | They send nothing and do not wait when the nameservers read first already equal the requested set | What GoDaddy answers to a change that changes nothing is not known. This is the common case of putting existing nameservers under Terraform without an import. |
| A failed `SetNameservers` is returned as GoDaddy's error | The error also names the nameservers read before it | A write can be applied and still report failure. Create then has no state, so the error is the only place the rollback value survives. |
| With an `http://` base URL every operation returns an error | Destroy does not check the base URL | Destroy sends nothing. Refusing would only stop the resource leaving state. |
| The live test runs when `GODADDY_ACC_NAMESERVERS=1` | `GODADDY_ACC_NAMESERVERS` holds the target nameservers, separated by commas | The test needs to be told where to move the domain. One variable does both jobs. |

**Not built, on purpose.**

- No warning in the plan when `customer` is added to an existing resource. That replaces it, which sends nothing on destroy and records `previous_nameservers` again on create. The documentation says so.
- No check that the new nameservers serve the zone. The documentation warns instead.
- No configurable timeout. Two minutes is fixed, as in the spec.
- No change to the provider's `token` description, which names only the record scopes. The mux requires the framework half and the frozen SDKv2 half to declare identical provider schemas, descriptions included (`TestMuxServesBothProviders` fails otherwise). `docs/index.md` is corrected by hand instead.

**Added after review.** Create and update warn when none of the new nameservers is GoDaddy's (spec, "Resource: `godaddy_dns_record`", "Read": "gives the matching warning"). A 404 on the domain says GoDaddy does not know the domain, not that it holds no zone file.

## File structure

| File | Action | Responsibility |
|---|---|---|
| `internal/provider/safety.go` | modify | `providerData.ready`, shared by both resources; `nameserverLocks` |
| `internal/provider/dns_record_resource.go` | modify | `ready` now calls `providerData.ready` |
| `internal/provider/fake_godaddy_test.go` | modify | the fake accepts `PATCH /v1/domains/{domain}` and shows the change late |
| `internal/provider/nameservers_ops.go` | create | read, change and wait; the destroy warning; the warning for nameservers that are not GoDaddy's |
| `internal/provider/nameservers_ops_test.go` | create | tests of the above against the fake |
| `internal/provider/domain_nameservers_resource.go` | create | schema, validation, create, read, update, delete, import |
| `internal/provider/domain_nameservers_resource_test.go` | create | tests through Terraform against the fake |
| `internal/provider/domain_nameservers_acc_test.go` | create | the live test; skipped unless asked for |
| `internal/provider/provider.go` | modify | register the resource |
| `main_test.go` | modify | the mux serves the new resource |
| `docs/resources/domain_nameservers.md` | create | the resource's page |
| `README.md`, `docs/index.md` | modify | mention the resource, its scope and its import ID |
| `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md` | modify | the departures above; step 6 done |

---

### Task 0: Branch

- [ ] **Step 1: Start from an up-to-date `main`**

```bash
git checkout main && git pull --ff-only
git checkout -b feat/godaddy-domain-nameservers
```

If the branch already exists because this plan was committed on it, run `git checkout feat/godaddy-domain-nameservers` instead.

- [ ] **Step 2: Check the starting point is green**

Run: `go build ./... && make lint && go test ./... -count=1`
Expected: `0 issues.` and four lines starting `ok`.

---

### Task 1: Shared pieces

No new behaviour. The readiness check moves from `dnsRecordResource` to `providerData` so the new resource can use it, a second set of locks is added, and the fake learns the nameserver `PATCH`. The existing tests are the check.

**Files:**
- Modify: `internal/provider/safety.go`
- Modify: `internal/provider/dns_record_resource.go`
- Modify: `internal/provider/fake_godaddy_test.go`

- [ ] **Step 1: Move the readiness check to `providerData`**

In `internal/provider/safety.go`, add this import, in the block with `api`:

```go
	"github.com/hashicorp/terraform-plugin-framework/diag"
```

In `baseURLProblem`, the last `return` names `godaddy_dns_record`. Change those words to `This resource`, so the line reads:

```go
	return fmt.Sprintf("baseurl is %q, which is not HTTPS. This resource will not send the API token over an unencrypted connection. Use an https:// URL, or remove baseurl to use GoDaddy's production API.", raw)
```

Directly after `baseURLProblem`, add:

```go
// ready reports whether a resource may send requests. It is the first thing
// every operation that sends one checks. resourceType is the name used in
// the error, such as godaddy_dns_record. d is nil when the provider could
// not be configured.
func (d *providerData) ready(resourceType string, diags *diag.Diagnostics) bool {
	if d == nil || d.client == nil {
		diags.AddError("The GoDaddy provider is not configured",
			resourceType+" has no API client. Check the provider's token and baseurl.")
		return false
	}
	if detail := baseURLProblem(d.baseURL); detail != "" {
		diags.AddError("Refusing to use this baseurl", detail)
		return false
	}
	return true
}
```

Directly after the line `var groupLocks keyedMutex`, add:

```go

// nameserverLocks serialises changes to one domain's nameservers within this
// process, with the same limit as groupLocks.
var nameserverLocks keyedMutex
```

- [ ] **Step 2: Make `dnsRecordResource.ready` use it**

In `internal/provider/dns_record_resource.go`, replace the whole `ready` method, including its comment (from `// ready reports whether the resource may send requests.` to its closing brace), with:

```go
func (r *dnsRecordResource) ready(diags *diag.Diagnostics) bool {
	return r.data.ready("godaddy_dns_record", diags)
}
```

In `internal/provider/provider.go`, the comment on `Configure` ends `(see dnsRecordResource.ready)`. Change it to `(see providerData.ready)`.

- [ ] **Step 3: Teach the fake the nameserver change**

In `internal/provider/fake_godaddy_test.go`, in the `fakeGoDaddy` struct, replace the line `	nameservers []string` with:

```go
	nameservers []string
	// A nameserver change is accepted at once and shown by reads later
	// (probe P6). pending holds an accepted change; it replaces nameservers
	// after staleReads more reads of the domain. lag is the staleReads a new
	// change starts with.
	pending         []string
	staleReads      int
	lag             int
	ownsNameservers bool // the test's resource may change the nameservers
```

In `handle`, the case for `GET /v1/domains/{domain}` starts with the line `	case len(parts) == 1 && r.Method == http.MethodGet:`. Directly after that line, add:

```go
		if f.pending != nil {
			if f.staleReads == 0 {
				f.nameservers, f.pending = f.pending, nil
			} else {
				f.staleReads--
			}
		}
```

Directly before the comment `	// GET /v1/domains/{domain}/records?limit=&offset=`, add a new case:

```go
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

```

A test of `godaddy_dns_record` leaves `ownsNameservers` false, so a nameserver change sent by that resource fails its test.

- [ ] **Step 4: Run the tests**

Run: `gofmt -l internal && go build ./... && make lint && go test ./internal/provider -count=1`
Expected: `gofmt` prints nothing, `0 issues.`, and `ok`. `TestReadyRefusesBeforeAnyRequest` and `TestDNSRecord_refusesAnUnencryptedBaseURL` are the tests that cover the moved check.

- [ ] **Step 5: Commit**

```bash
git add internal/provider/safety.go internal/provider/dns_record_resource.go internal/provider/provider.go internal/provider/fake_godaddy_test.go
git commit -F - <<'EOF'
refactor: share the readiness check and teach the fake the nameserver change

The check that a resource may send requests moves to providerData, so a
second resource can use it. The fake accepts PATCH /v1/domains/{domain}
and shows the change to reads late, as GoDaddy does.

Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>
EOF
```

---

### Task 2: Operations

What the resource does at GoDaddy, with no Terraform in it.

**Files:**
- Create: `internal/provider/nameservers_ops_test.go`
- Create: `internal/provider/nameservers_ops.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/provider/nameservers_ops_test.go`:

```go
package provider

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const domainPath = "/v1/domains/" + fakeDomain

var (
	goDaddyNS = []string{"ns01.domaincontrol.com", "ns02.domaincontrol.com"}
	awsNS     = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
)

// fastPolls makes the wait for a nameserver change take no time.
func fastPolls(t *testing.T) {
	t.Helper()
	old := nameserverPollInterval
	nameserverPollInterval = time.Millisecond
	t.Cleanup(func() { nameserverPollInterval = old })
}

// nameserverFake is a fake whose nameservers the test may change. It owns
// no record group, so any request about records fails the test.
func nameserverFake(t *testing.T) *fakeGoDaddy {
	t.Helper()
	fastPolls(t)
	f := newFakeGoDaddy(t)
	f.ownsNameservers = true
	return f
}

func TestCanonicalNameservers(t *testing.T) {
	got := canonicalNameservers([]string{"NS02.DomainControl.com.", "ns01.domaincontrol.com", "ns02.domaincontrol.com"})
	if !reflect.DeepEqual(got, goDaddyNS) {
		t.Errorf("got %v, want %v", got, goDaddyNS)
	}
	if !sameNameservers([]string{"B.example.net", "a.example.net."}, []string{"a.example.net", "b.example.net"}) {
		t.Error("case, order and a trailing dot made two sets differ")
	}
	if sameNameservers(goDaddyNS, awsNS) {
		t.Error("different sets compared equal")
	}
}

func TestChangeNameservers(t *testing.T) {
	ctx := context.Background()

	t.Run("a stale read does not end the wait", func(t *testing.T) {
		f := nameserverFake(t)
		f.lag = 2
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS)
		if err != nil || len(notices) != 0 {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
		// The fake started with one nameserver in upper case.
		if !reflect.DeepEqual(previous, goDaddyNS) {
			t.Errorf("previous = %v, want %v in canonical form", previous, goDaddyNS)
		}
		// One read first, two polls that show the old set, one that shows
		// the new set in upper case and in reverse order.
		if reads := f.count("GET " + domainPath); reads != 4 {
			t.Errorf("%d reads, want 4: %v", reads, f.log())
		}
		if !sameNameservers(f.nameservers, awsNS) {
			t.Errorf("GoDaddy holds %v", f.nameservers)
		}
		f.check(t)
	})

	t.Run("nothing is sent when the nameservers are already right", func(t *testing.T) {
		f := nameserverFake(t)
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, []string{"ns02.domaincontrol.com", "ns01.domaincontrol.com"})
		if err != nil || len(notices) != 0 || !reflect.DeepEqual(previous, goDaddyNS) {
			t.Fatalf("previous = %v, notices = %v, err = %v", previous, notices, err)
		}
		if got := f.log(); len(got) != 1 {
			t.Errorf("requests = %v, want the one read", got)
		}
	})

	t.Run("a change that never shows gives a warning after 12 polls", func(t *testing.T) {
		f := nameserverFake(t)
		f.lag = 1000
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS)
		if err != nil || !reflect.DeepEqual(previous, goDaddyNS) {
			t.Fatalf("previous = %v, err = %v; a timeout must not lose the previous nameservers", previous, err)
		}
		if len(notices) != 1 || !strings.Contains(notices[0].Detail, "ns01.domaincontrol.com, ns02.domaincontrol.com") {
			t.Errorf("notices = %v, want one that names the previous nameservers", notices)
		}
		if reads := f.count("GET " + domainPath); reads != 1+nameserverPolls {
			t.Errorf("%d reads, want 1 and %d polls", reads, nameserverPolls)
		}
	})

	t.Run("a poll that fails gives a warning, not an error", func(t *testing.T) {
		f := nameserverFake(t)
		f.reply("GET "+domainPath,
			fakeReply{status: http.StatusOK, body: `{"nameServers":["ns01.domaincontrol.com","ns02.domaincontrol.com"]}`},
			fakeReply{status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")})
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS)
		if err != nil || !reflect.DeepEqual(previous, goDaddyNS) {
			t.Fatalf("previous = %v, err = %v", previous, err)
		}
		if len(notices) != 1 || !strings.Contains(notices[0].Detail, "failed") {
			t.Errorf("notices = %v", notices)
		}
		if reads := f.count("GET " + domainPath); reads != 2 {
			t.Errorf("%d reads, want 2: polling must stop at the failure", reads)
		}
	})

	t.Run("a cancelled wait stops at once with a warning", func(t *testing.T) {
		f := nameserverFake(t)
		nameserverPollInterval = time.Hour
		cancelled, cancel := context.WithCancel(ctx)
		f.before = func(method, _ string) {
			if method == http.MethodPatch {
				// After the change has been answered, while the wait sleeps.
				time.AfterFunc(20*time.Millisecond, cancel)
			}
		}
		_, notices, err := changeNameservers(cancelled, f.client(t), "", fakeDomain, awsNS)
		if err != nil || len(notices) != 1 || !strings.Contains(notices[0].Detail, "cancelled") {
			t.Errorf("notices = %v, err = %v", notices, err)
		}
	})

	t.Run("a refused change is an error and nothing is polled", func(t *testing.T) {
		refusals := map[string]fakeReply{
			"not eligible":      {status: http.StatusConflict, body: problemJSON("INELIGIBLE_DOMAIN", "The domain is not eligible")},
			"At least two NS":   {status: http.StatusUnprocessableEntity, body: problemJSON("MISSING_NAME_SERVER", "At least two NS records must be specified in the request body")},
			"doesn't fulfill s": {status: http.StatusUnprocessableEntity, body: problemJSON("INVALID_BODY", "Request body doesn't fulfill schema")},
		}
		for message, reply := range refusals {
			f := nameserverFake(t)
			f.reply("PATCH "+domainPath, reply)
			_, _, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS)
			if err == nil || !strings.Contains(err.Error(), message) || !strings.Contains(err.Error(), "ns01.domaincontrol.com, ns02.domaincontrol.com") {
				t.Errorf("err = %v, want GoDaddy's message %q and the nameservers found before", err, message)
			}
			if reads := f.count("GET " + domainPath); reads != 1 {
				t.Errorf("%s: %d reads, want 1", message, reads)
			}
		}
	})

	t.Run("a failed first read sends no change", func(t *testing.T) {
		f := nameserverFake(t)
		_, _, err := changeNameservers(ctx, f.client(t), "", "unknown.example", awsNS)
		if err == nil || !strings.Contains(err.Error(), "does not know the domain unknown.example") {
			t.Errorf("err = %v", err)
		}
		if got := f.count("PATCH /v1/domains/unknown.example"); got != 0 {
			t.Errorf("%d changes were sent", got)
		}
	})
}

func TestReadNameservers(t *testing.T) {
	ctx := context.Background()
	f := nameserverFake(t)

	got, err := readNameservers(ctx, f.client(t), "", fakeDomain)
	if err != nil || !reflect.DeepEqual(got, goDaddyNS) {
		t.Errorf("got %v, err = %v", got, err)
	}

	// There is no "gone": each of these is an error.
	for name, reply := range map[string]fakeReply{
		"401":            {status: http.StatusUnauthorized},
		"403":            {status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")},
		"unknown domain": {status: http.StatusNotFound, body: problemJSON("UNKNOWN_DOMAIN", "no zone")},
		"no nameservers": {status: http.StatusOK, body: `{"domain":"example.org"}`},
	} {
		f.reply("GET "+domainPath, reply)
		if got, err := readNameservers(ctx, f.client(t), "", fakeDomain); err == nil {
			t.Errorf("%s: got %v and no error", name, got)
		}
	}
}

// Two changes to one domain must not interleave: if both read before either
// writes, both record the same nameservers as "previous".
func TestTwoNameserverChangesDoNotInterleave(t *testing.T) {
	f := nameserverFake(t)
	f.before = func(method, _ string) {
		if method == http.MethodPatch {
			time.Sleep(50 * time.Millisecond) // room for the other change to read
		}
	}
	other := []string{"ns1.example.net", "ns2.example.net"}

	var wg sync.WaitGroup
	results := make([][]string, 2)
	for i, want := range [][]string{awsNS, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			previous, _, err := changeNameservers(context.Background(), f.client(t), "", fakeDomain, want)
			if err != nil {
				t.Error(err)
			}
			results[i] = previous
		}()
	}
	wg.Wait()

	// Whichever ran second must have found what the first one set.
	first, second := results[0], results[1]
	if !reflect.DeepEqual(first, goDaddyNS) {
		first, second = second, first
	}
	if !reflect.DeepEqual(first, goDaddyNS) || reflect.DeepEqual(second, goDaddyNS) {
		t.Errorf("the changes found %v and %v: both read before either wrote", results[0], results[1])
	}
}

func TestLeftInPlaceNamesTheNameservers(t *testing.T) {
	n := leftInPlace(fakeDomain, awsNS)
	if !strings.Contains(n.Detail, "ns-1.awsdns-01.org, ns-2.awsdns-02.net") || !strings.Contains(n.Detail, fakeDomain) {
		t.Errorf("detail = %q", n.Detail)
	}
}

func TestNotServedByGoDaddy(t *testing.T) {
	if got := notServedByGoDaddy(fakeDomain, []string{"ns1.example.net", "NS02.DOMAINCONTROL.COM."}); got != nil {
		t.Errorf("one GoDaddy nameserver is enough, got %v", got)
	}
	got := notServedByGoDaddy(fakeDomain, awsNS)
	if len(got) != 1 || !strings.Contains(got[0].Detail, "not being served") || !strings.Contains(got[0].Detail, awsNS[0]) {
		t.Errorf("got %v, want one warning that names the nameservers", got)
	}
}
```

What to notice in it:

- `nameserverFake` sets the poll interval to a millisecond for the test. Every test of the nameservers resource starts from it.
- `f.lag = 2` makes the first two reads after a change show the old nameservers. That is the test that the first read is not trusted.
- The fake stores a change in upper case and in reverse order, so every test that sees the wait end also shows that comparison ignores case and order.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/provider -run 'Nameserver|LeftInPlace' -count=1`
Expected: a build failure naming `nameserverPollInterval`, `canonicalNameservers`, `changeNameservers`, `readNameservers` and `leftInPlace` as undefined.

- [ ] **Step 3: Write the implementation**

Create `internal/provider/nameservers_ops.go`:

```go
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// nameserverPolls is how many times a change is looked for before the wait
// gives up. With nameserverPollInterval that is two minutes.
const nameserverPolls = 12

// nameserverPollInterval is the time between two looks. GoDaddy accepts a
// change at once and its reads show it 10 to 20 seconds later (probe P6).
// It is a variable so that tests do not wait.
var nameserverPollInterval = 10 * time.Second

// canonicalNameservers returns hosts in lower case with no trailing dot,
// sorted, each once. GoDaddy returns nameservers in any case and any order.
func canonicalNameservers(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, canonicalHost(h))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func sameNameservers(a, b []string) bool {
	return slices.Equal(canonicalNameservers(a), canonicalNameservers(b))
}

// explainDomain adds what a caller needs to know to an error from a request
// about the domain itself. It does not use explain's text for a 404: that is
// about a missing zone file, and a domain whose DNS is hosted elsewhere is
// the usual case here.
func explainDomain(domain string, err error) error {
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return fmt.Errorf("GoDaddy does not know the domain %s in this account (%w)", domain, err)
	}
	return explain(group{Domain: domain}, err)
}

// notServedByGoDaddy is the warning create and update give when none of the
// new nameservers is GoDaddy's: from then on no resolver asks GoDaddy.
func notServedByGoDaddy(domain string, nameservers []string) []notice {
	for _, ns := range nameservers {
		if strings.HasSuffix(canonicalHost(ns), goDaddyNameserverSuffix) {
			return nil
		}
	}
	return []notice{{
		"These nameservers are not GoDaddy's",
		fmt.Sprintf("The nameservers of %s are now %s. None of them is GoDaddy's, so the DNS records held at GoDaddy for this domain are not being served. The new DNS host must already serve the zone.",
			domain, strings.Join(nameservers, ", ")),
	}}
}

// readNameservers returns a domain's nameservers in canonical form.
func readNameservers(ctx context.Context, client *api.Client, customer, domain string) ([]string, error) {
	found, err := client.GetNameservers(ctx, customer, domain)
	if err != nil {
		return nil, explainDomain(domain, err)
	}
	if len(found) == 0 {
		// Every domain has nameservers. Reporting none would make the next
		// plan look like a change from nothing.
		return nil, fmt.Errorf("GoDaddy returned no nameservers for %s", domain)
	}
	return canonicalNameservers(found), nil
}

// changeNameservers makes want the domain's nameservers and waits until
// GoDaddy's reads show them. It returns the nameservers it found first, in
// canonical form. Create stores those; update ignores them.
//
// Once GoDaddy has accepted the change there is no error result, only
// notices. An error would leave a create without state. The next apply would
// then create again and record the new nameservers as the previous ones, and
// the value kept for rollback would be lost.
func changeNameservers(ctx context.Context, client *api.Client, customer, domain string, want []string) (previous []string, notices []notice, err error) {
	unlock := nameserverLocks.lock(customer + "/" + domain)
	defer unlock()

	previous, err = readNameservers(ctx, client, customer, domain)
	if err != nil {
		return nil, nil, err
	}
	if sameNameservers(previous, want) {
		// Nothing to change, so nothing to send and nothing to wait for.
		return previous, nil, nil
	}
	if err := client.SetNameservers(ctx, customer, domain, want); err != nil {
		// The change may have been applied all the same, for example when
		// the answer is lost, so say what was there before.
		return nil, nil, fmt.Errorf("%w. Before this attempt the nameservers of %s were %s", explainDomain(domain, err), domain, strings.Join(previous, ", "))
	}
	return previous, waitForNameservers(ctx, client, customer, domain, want, previous), nil
}

// waitForNameservers looks for want every nameserverPollInterval, at most
// nameserverPolls times. It waits before the first look: a read sent
// straight after a change still shows the old nameservers.
func waitForNameservers(ctx context.Context, client *api.Client, customer, domain string, want, previous []string) []notice {
	unconfirmed := func(why string) []notice {
		return []notice{{
			"The nameserver change is not visible yet",
			fmt.Sprintf("GoDaddy accepted the change of nameservers for %s to %s, but %s. State holds the new nameservers; the next plan shows whether GoDaddy does too. The previous nameservers were %s.",
				domain, strings.Join(want, ", "), why, strings.Join(previous, ", ")),
		}}
	}
	for poll := 0; poll < nameserverPolls; poll++ {
		select {
		case <-ctx.Done():
			return unconfirmed("the operation was cancelled before a read showed it")
		case <-time.After(nameserverPollInterval):
		}
		found, err := client.GetNameservers(ctx, customer, domain)
		if err != nil {
			return unconfirmed(fmt.Sprintf("the read that checks for it failed: %s", err))
		}
		if sameNameservers(found, want) {
			return nil
		}
	}
	return unconfirmed(fmt.Sprintf("no read showed it within %s", nameserverPolls*nameserverPollInterval))
}

// leftInPlace is the warning destroy gives. Destroy sends nothing: there is
// no such thing as a domain without nameservers, and moving a live domain's
// delegation on destroy would take it offline.
func leftInPlace(domain string, nameservers []string) notice {
	return notice{
		"The nameservers were not changed",
		fmt.Sprintf("Destroying godaddy_domain_nameservers only stops Terraform managing the nameservers of %s. They are still %s. To change them, do it in GoDaddy's console or with another godaddy_domain_nameservers resource.",
			domain, strings.Join(nameservers, ", ")),
	}
}
```

`explain`, `group`, `notice` and `canonicalHost` already exist in this package (`dns_record_ops.go`, `normalize.go`). `explain` adds a hint to a 403. Its text for a 404 is about a missing zone file, which is wrong here, so `explainDomain` handles a 404 itself. `goDaddyNameserverSuffix` is in `safety.go`.

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/provider -run 'Nameserver|LeftInPlace' -count=1 -race`
Expected: `ok`.

- [ ] **Step 5: Check that the lock test can fail**

In `nameservers_ops.go`, change the line `	unlock := nameserverLocks.lock(customer + "/" + domain)` to `	unlock := func() {}`.

Run: `go test ./internal/provider -run TestTwoNameserverChangesDoNotInterleave -count=1`
Expected: FAIL, with `both read before either wrote`.

Put the line back. Run the same command. Expected: `ok`.

- [ ] **Step 6: Lint and commit**

Run: `make lint`
Expected: `0 issues.`

```bash
git add internal/provider/nameservers_ops.go internal/provider/nameservers_ops_test.go
git commit -F - <<'EOF'
feat: add the nameserver operations

Read a domain's nameservers, change them, and wait until GoDaddy's reads
show the change. Once GoDaddy has accepted a change, a wait that fails
or times out is a warning: an error would lose the previous nameservers
that create keeps for rollback.

Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>
EOF
```

---

### Task 3: The resource

**Files:**
- Create: `internal/provider/domain_nameservers_resource_test.go`
- Create: `internal/provider/domain_nameservers_resource.go`
- Modify: `internal/provider/provider.go`
- Modify: `main_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/provider/domain_nameservers_resource_test.go`:

```go
package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// These tests drive godaddy_domain_nameservers through a real Terraform
// binary against the fake. The fake owns no record group here, so a request
// about records fails the test in fake.check.

const nsAddress = "godaddy_domain_nameservers.ns"

// nsConfig returns the resource with the given nameservers. extra is put in
// the block as it is, for customer.
func nsConfig(extra string, nameservers ...string) string {
	quoted := make([]string, len(nameservers))
	for i, ns := range nameservers {
		quoted[i] = fmt.Sprintf("%q", ns)
	}
	return fmt.Sprintf("resource \"godaddy_domain_nameservers\" \"ns\" {\n  domain      = \"example.org\"\n  nameservers = [%s]\n%s}\n",
		strings.Join(quoted, ", "), extra)
}

func TestDomainNameservers_lifecycle(t *testing.T) {
	f := nameserverFake(t)
	f.lag = 2
	changes := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := f.count("PATCH " + domainPath); got != want {
				return fmt.Errorf("%d nameserver changes sent, want %d", got, want)
			}
			return nil
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				// Create. The fake shows the change two reads late, in upper
				// case and in reverse order. The framework then plans again
				// and fails the step if that plan is not empty.
				Config:           config(f.URL, nsConfig("", awsNS...)),
				ConfigPlanChecks: expectAction(nsAddress, plancheck.ResourceActionCreate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nsAddress, "id", "example.org"),
					resource.TestCheckResourceAttr(nsAddress, "nameservers.#", "2"),
					resource.TestCheckTypeSetElemAttr(nsAddress, "nameservers.*", "ns-1.awsdns-01.org"),
					resource.TestCheckResourceAttr(nsAddress, "previous_nameservers.#", "2"),
					// The fake started with NS01.DOMAINCONTROL.COM.
					resource.TestCheckTypeSetElemAttr(nsAddress, "previous_nameservers.*", "ns01.domaincontrol.com"),
					resource.TestCheckTypeSetElemAttr(nsAddress, "previous_nameservers.*", "ns02.domaincontrol.com"),
					resource.TestCheckNoResourceAttr(nsAddress, "customer"),
					changes(1),
				),
			},
			{
				// A change of nameservers is an update in place, and does
				// not touch previous_nameservers.
				Config:           config(f.URL, nsConfig("", "ns1.example.net", "ns2.example.net", "ns3.example.net")),
				ConfigPlanChecks: expectAction(nsAddress, plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nsAddress, "nameservers.#", "3"),
					resource.TestCheckResourceAttr(nsAddress, "previous_nameservers.#", "2"),
					resource.TestCheckTypeSetElemAttr(nsAddress, "previous_nameservers.*", "ns01.domaincontrol.com"),
					changes(2),
				),
			},
			{
				// Drift: someone changes the nameservers elsewhere. The plan
				// shows it and the apply puts them back.
				PreConfig: func() {
					f.mu.Lock()
					f.nameservers = []string{"NS1.ELSEWHERE.EXAMPLE", "ns2.elsewhere.example"}
					f.mu.Unlock()
				},
				Config:           config(f.URL, nsConfig("", "ns1.example.net", "ns2.example.net", "ns3.example.net")),
				ConfigPlanChecks: expectAction(nsAddress, plancheck.ResourceActionUpdate),
				Check:            changes(3),
			},
			{
				// Import gives the same state, apart from previous_nameservers,
				// which import cannot know.
				ResourceName:            nsAddress,
				ImportState:             true,
				ImportStateId:           "example.org",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"previous_nameservers"},
			},
		},
	})

	// Destroy ran at the end of the test case. It must have sent nothing.
	if got := f.count("PATCH " + domainPath); got != 3 {
		t.Errorf("%d nameserver changes sent, want 3: destroy must send none", got)
	}
	if last := f.log()[len(f.log())-1]; !strings.HasPrefix(last, http.MethodGet) {
		t.Errorf("the last request was %s; destroy must send none", last)
	}
	if !sameNameservers(f.nameservers, []string{"ns1.example.net", "ns2.example.net", "ns3.example.net"}) {
		t.Errorf("after destroy GoDaddy holds %v", f.nameservers)
	}
	f.check(t)
}

// Adding customer replaces the resource, and every request then carries the
// shopper header. An import with the customer in the ID does the same.
func TestDomainNameservers_customer(t *testing.T) {
	f := nameserverFake(t)
	shopperFrom := 0
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(f.URL, nsConfig("", awsNS...)),
			},
			{
				PreConfig: func() { shopperFrom = len(f.log()) },
				// Other nameservers, so that the create sends a change.
				Config:           config(f.URL, nsConfig("  customer    = \"1234\"\n", "ns1.example.net", "ns2.example.net")),
				ConfigPlanChecks: expectAction(nsAddress, plancheck.ResourceActionDestroyBeforeCreate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nsAddress, "customer", "1234"),
					resource.TestCheckResourceAttr(nsAddress, "id", "example.org"),
				),
			},
			{
				ResourceName:            nsAddress,
				ImportState:             true,
				ImportStateId:           "1234/example.org",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"previous_nameservers"},
			},
		},
	})

	f.mu.Lock()
	defer f.mu.Unlock()
	changed := false
	for i := shopperFrom; i < len(f.requests); i++ {
		// The plan that found the replace still read without the header.
		if strings.HasPrefix(f.requests[i], http.MethodPatch) {
			changed = true
			if f.shopperIDs[i] != "1234" {
				t.Errorf("the change was sent with shopper ID %q", f.shopperIDs[i])
			}
		}
	}
	if !changed || f.shopperIDs[len(f.shopperIDs)-1] != "1234" {
		t.Errorf("after customer was set: %v with shopper IDs %v", f.requests[shopperFrom:], f.shopperIDs[shopperFrom:])
	}
	if len(f.violations) != 0 {
		t.Errorf("requests outside the nameservers: %v", f.violations)
	}
}

// A change that GoDaddy accepts but never shows still ends with the resource
// in state, previous_nameservers included.
func TestDomainNameservers_timeoutKeepsState(t *testing.T) {
	f := nameserverFake(t)
	f.lag = nameserverPolls // every poll is stale; the read after them is not
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(f.URL, nsConfig("", awsNS...)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nsAddress, "previous_nameservers.#", "2"),
					resource.TestCheckTypeSetElemAttr(nsAddress, "previous_nameservers.*", "ns01.domaincontrol.com"),
					func(*terraform.State) error {
						// The read before the change, then the polls. Nothing
						// else has read the domain yet.
						if got := f.count("GET " + domainPath); got != 1+nameserverPolls {
							return fmt.Errorf("%d reads, want 1 and %d polls", got, nameserverPolls)
						}
						return nil
					},
				),
			},
		},
	})
	f.check(t)
}

func TestDomainNameservers_validation(t *testing.T) {
	f := nameserverFake(t)
	cases := map[string]string{
		nsConfig("", "ns1.example.net"):                                          "GoDaddy requires at least two",
		nsConfig("", "NS1.example.net", "ns2.example.net"):                       `as "ns1.example.net"`,
		nsConfig("", "ns1.example.net.", "ns2.example.net"):                      `as "ns1.example.net"`,
		nsConfig("", "ns1", "ns2.example.net"):                                   "must be a full hostname",
		nsConfig("  customer    = \"\"\n", awsNS...):                             "customer is empty",
		strings.Replace(nsConfig("", awsNS...), "example.org", "Example.org", 1): `as "example.org"`,
	}
	var steps []resource.TestStep
	for body, want := range cases {
		steps = append(steps, resource.TestStep{
			Config:      config(f.URL, body),
			ExpectError: phrase(want),
		})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV5ProviderFactories: testProviders(), Steps: steps})
	if got := f.log(); len(got) != 0 {
		t.Errorf("validation sent requests: %v", got)
	}
}

func TestDomainNameservers_importRejectsBadIDs(t *testing.T) {
	f := nameserverFake(t)
	cases := map[string]string{
		"Example.org":       `as "example.org"`,
		"example":           "must be the domain",
		"/example.org":      "customer is empty",
		"1234/example.org/": "must be the domain",
	}
	var steps []resource.TestStep
	for id, want := range cases {
		steps = append(steps, resource.TestStep{
			Config:        config(f.URL, nsConfig("", awsNS...)),
			ResourceName:  nsAddress,
			ImportState:   true,
			ImportStateId: id,
			ExpectError:   phrase(want),
		})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV5ProviderFactories: testProviders(), Steps: steps})
	if got := f.log(); len(got) != 0 {
		t.Errorf("a refused import sent requests: %v", got)
	}
}

// With a base URL that is not HTTPS and not this machine, the resource
// refuses before it sends anything.
func TestDomainNameservers_refusesAnUnencryptedBaseURL(t *testing.T) {
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config:      config("http://godaddy.invalid", nsConfig("", awsNS...)),
				ExpectError: phrase(`Refusing to use this baseurl`),
			},
		},
	})
}

// A read that fails is an error and keeps the resource in state.
func TestDomainNameservers_readErrorKeepsTheResource(t *testing.T) {
	f := nameserverFake(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(f.URL, nsConfig("", awsNS...)),
			},
			{
				PreConfig: func() {
					f.reply("GET "+domainPath, fakeReply{status: http.StatusNotFound, body: problemJSON("UNKNOWN_DOMAIN", "no zone")})
				},
				Config:      config(f.URL, nsConfig("", awsNS...)),
				ExpectError: phrase("does not know the domain example.org"),
			},
			{
				// Still in state: nothing to create, nothing to change.
				Config:           config(f.URL, nsConfig("", awsNS...)),
				ConfigPlanChecks: expectAction(nsAddress, plancheck.ResourceActionNoop),
			},
		},
	})
	f.check(t)
}
```

What to notice in it:

- terraform-plugin-testing plans again after every applied step and fails the step if that plan is not empty. So every applied step is also the test "a second plan after apply is empty".
- It destroys everything at the end of a test case. The lines after `resource.UnitTest` in the lifecycle test are what check that destroy sent nothing.
- A warning cannot be seen from these tests. The destroy warning's text is tested in `TestLeftInPlaceNamesTheNameservers`, and the timeout warning in `TestChangeNameservers`.
- In the timeout test, `f.lag = nameserverPolls` makes all 12 polls stale and the read after them fresh. That read is the refresh the framework runs after the step, so the plan that follows is empty.

In `main_test.go`, replace:

```go
	if _, ok := resp.ResourceSchemas["godaddy_dns_record"]; !ok {
		t.Error("godaddy_dns_record is not served; the framework half is missing")
	}
```

with:

```go
	for _, name := range []string{"godaddy_dns_record", "godaddy_domain_nameservers"} {
		if _, ok := resp.ResourceSchemas[name]; !ok {
			t.Errorf("%s is not served; the framework half is missing it", name)
		}
	}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test . ./internal/provider -run 'DomainNameservers|Mux' -count=1 2>&1 | tail -20`
Expected: FAIL. The mux test says `godaddy_domain_nameservers is not served`. The resource tests fail with an error from Terraform that the provider does not support the resource type `godaddy_domain_nameservers`.

- [ ] **Step 3: Write the resource**

Create `internal/provider/domain_nameservers_resource.go`:

```go
package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const nameserversType = "godaddy_domain_nameservers"

var (
	_ resource.Resource                   = (*domainNameserversResource)(nil)
	_ resource.ResourceWithConfigure      = (*domainNameserversResource)(nil)
	_ resource.ResourceWithValidateConfig = (*domainNameserversResource)(nil)
	_ resource.ResourceWithImportState    = (*domainNameserversResource)(nil)
)

// domainNameserversResource is godaddy_domain_nameservers. It is the
// Terraform side only; what it does at GoDaddy is in nameservers_ops.go.
type domainNameserversResource struct {
	data *providerData
}

// NewDomainNameserversResource returns the godaddy_domain_nameservers resource.
func NewDomainNameserversResource() resource.Resource {
	return &domainNameserversResource{}
}

type domainNameserversModel struct {
	ID          types.String `tfsdk:"id"`
	Domain      types.String `tfsdk:"domain"`
	Customer    types.String `tfsdk:"customer"`
	Nameservers types.Set    `tfsdk:"nameservers"`
	Previous    types.Set    `tfsdk:"previous_nameservers"`
}

func (r *domainNameserversResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_nameservers"
}

func (r *domainNameserversResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sets the nameservers a GoDaddy domain is delegated to. It does not copy DNS records: the new nameservers must already serve the zone. " +
			"Destroying this resource sends nothing to GoDaddy and leaves the nameservers as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The domain name.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"nameservers": schema.SetAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "The hostnames of the nameservers, at least two, in lower case with no trailing dot.",
			},
			"customer": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"previous_nameservers": schema.SetAttribute{
				Computed:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "The nameservers the domain had when this resource was created, for putting them back by hand. It never changes afterwards, and is empty after an import.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *domainNameserversResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("%s was given %T. This is a bug in the provider.", nameserversType, req.ProviderData))
		return
	}
	r.data = data
}

// nameserversProblems checks every known value of a configuration or a
// plan. A value that is not known yet is skipped: nameservers often come
// from another resource, such as a hosted zone that does not exist yet.
func nameserversProblems(ctx context.Context, m domainNameserversModel) ([]problem, diag.Diagnostics) {
	var problems []problem
	if !m.Domain.IsUnknown() {
		if detail := domainProblem(m.Domain.ValueString()); detail != "" {
			problems = append(problems, problem{"domain", "Invalid domain", detail})
		}
	}
	if !m.Customer.IsNull() && !m.Customer.IsUnknown() {
		if detail := customerProblem(m.Customer.ValueString()); detail != "" {
			problems = append(problems, problem{"customer", "Invalid customer", detail})
		}
	}
	if m.Nameservers.IsUnknown() {
		return problems, nil
	}
	var hosts []types.String
	if diags := m.Nameservers.ElementsAs(ctx, &hosts, false); diags.HasError() {
		return nil, diags
	}
	if len(hosts) < 2 {
		problems = append(problems, problem{"nameservers", "Too few nameservers",
			fmt.Sprintf("nameservers has %d. GoDaddy requires at least two.", len(hosts))})
	}
	for _, h := range hosts {
		if h.IsUnknown() {
			continue
		}
		host := h.ValueString()
		detail := hostProblem(host)
		if detail == "" && !strings.Contains(host, ".") {
			detail = "it must be a full hostname such as ns1.example.net"
		}
		if detail != "" {
			problems = append(problems, problem{"nameservers", "Invalid nameserver", fmt.Sprintf("nameserver %q is not valid: %s", host, detail)})
		}
	}
	return problems, nil
}

// ValidateConfig runs at validate and plan time. Nothing in it needs GoDaddy.
func (r *domainNameserversResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config domainNameserversModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	problems, diags := nameserversProblems(ctx, config)
	resp.Diagnostics.Append(diags...)
	addProblems(&resp.Diagnostics, problems)
}

// change is create and update: both set the nameservers and wait. It returns
// the nameservers found before the change.
func (r *domainNameserversResource) change(ctx context.Context, plan domainNameserversModel, diags *diag.Diagnostics) (previous []string, ok bool) {
	if !r.data.ready(nameserversType, diags) {
		return nil, false
	}
	// Values that were unknown when the configuration was validated are
	// known now, so check again before anything is sent.
	problems, problemDiags := nameserversProblems(ctx, plan)
	diags.Append(problemDiags...)
	addProblems(diags, problems)
	var want []string
	diags.Append(plan.Nameservers.ElementsAs(ctx, &want, false)...)
	if diags.HasError() {
		return nil, false
	}

	previous, notices, err := changeNameservers(ctx, r.data.client, plan.Customer.ValueString(), plan.Domain.ValueString(), want)
	if err != nil {
		diags.AddError("Could not change the nameservers", err.Error())
		return nil, false
	}
	addNotices(diags, notices)
	addNotices(diags, notServedByGoDaddy(plan.Domain.ValueString(), want))
	return previous, true
}

func (r *domainNameserversResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainNameserversModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	previous, ok := r.change(ctx, plan, &resp.Diagnostics)
	if !ok {
		return
	}
	set, diags := types.SetValueFrom(ctx, types.StringType, previous)
	resp.Diagnostics.Append(diags...)
	plan.ID = plan.Domain
	plan.Previous = set
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read never removes the resource from state: a domain always has
// nameservers, so every failure to read them is an error.
func (r *domainNameserversResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state domainNameserversModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.data.ready(nameserversType, &resp.Diagnostics) {
		return
	}
	found, err := readNameservers(ctx, r.data.client, state.Customer.ValueString(), state.Domain.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Could not read the nameservers", err.Error())
		return
	}
	set, diags := types.SetValueFrom(ctx, types.StringType, found)
	resp.Diagnostics.Append(diags...)
	state.ID = state.Domain
	state.Nameservers = set
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *domainNameserversResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan domainNameserversModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// previous_nameservers is already in the plan, copied from state.
	if _, ok := r.change(ctx, plan, &resp.Diagnostics); !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete sends nothing, so it does not need a client or a safe baseurl.
func (r *domainNameserversResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state domainNameserversModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var remaining []string
	resp.Diagnostics.Append(state.Nameservers.ElementsAs(ctx, &remaining, false)...)
	addNotices(&resp.Diagnostics, []notice{leftInPlace(state.Domain.ValueString(), remaining)})
}

// ImportState accepts domain, or customer/domain for a reseller. It only
// fills in which domain to manage; Read then fetches the nameservers.
func (r *domainNameserversResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	customer, domain := types.StringNull(), req.ID
	if before, after, found := strings.Cut(req.ID, "/"); found {
		customer, domain = types.StringValue(before), after
		if detail := customerProblem(before); detail != "" {
			resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("The import ID is %q. %s", req.ID, detail))
			return
		}
	}
	if detail := domainProblem(domain); detail != "" {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("The import ID is %q. It must be the domain, such as example.org, or customer/domain for a reseller. %s", req.ID, detail))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("domain"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("customer"), customer)...)
	// Import cannot know what the nameservers were before this resource.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("previous_nameservers"), types.SetValueMust(types.StringType, nil))...)
}
```

`problem`, `addProblems`, `addNotices`, `domainProblem`, `customerProblem` and `hostProblem` already exist in this package.

Three things in it are easy to get wrong:

- After create, state must hold exactly the planned `nameservers`. Terraform rejects a resource whose state after apply differs from its plan. So create saves the plan, not what a read returned.
- `previous_nameservers` has the plan modifier `UseStateForUnknown`. That is what keeps it unchanged on update: the plan for an update already carries the value from state, and update saves the plan.
- Import sets `previous_nameservers` to an empty set, not to null. Read does not touch it.

- [ ] **Step 4: Register it**

In `internal/provider/provider.go`, in `Resources`, add a line after `		NewDNSRecordResource,`:

```go
		NewDomainNameserversResource,
```

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal main_test.go && go test . ./internal/provider -count=1 -race`
Expected: `gofmt` prints nothing; two lines starting `ok`.

- [ ] **Step 6: Check that two tests can fail**

In `nameservers_ops.go`, in `waitForNameservers`, change `poll < nameserverPolls` to `poll <= nameserverPolls`, so it polls 13 times.

Run: `go test ./internal/provider -run TestDomainNameservers_timeoutKeepsState -count=1`
Expected: FAIL with `14 reads, want 1 and 12 polls`. One poll too many is caught.

Put the line back.

In `domain_nameservers_resource.go`, in `Delete`, add this line before the closing brace:

```go
	_ = r.data.client.SetNameservers(ctx, "", state.Domain.ValueString(), []string{"a.example.net", "b.example.net"})
```

Run: `go test ./internal/provider -run TestDomainNameservers_lifecycle -count=1`
Expected: FAIL with `destroy must send none`.

Remove the line. Run `go test ./internal/provider -count=1`. Expected: `ok`.

- [ ] **Step 7: Lint and commit**

Run: `make lint`
Expected: `0 issues.`

```bash
git add internal/provider/domain_nameservers_resource.go internal/provider/domain_nameservers_resource_test.go internal/provider/provider.go main_test.go
git commit -F - <<'EOF'
feat: add godaddy_domain_nameservers

Sets the nameservers a domain is delegated to with
PATCH /v1/domains/{domain}, keeps the ones found at create time in
previous_nameservers, and sends nothing on destroy.

Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>
EOF
```

---

### Task 4: The live test

It is written and compiled here and not run. It skips unless four environment variables are set.

**Files:**
- Create: `internal/provider/domain_nameservers_acc_test.go`

- [ ] **Step 1: Write the test**

Create `internal/provider/domain_nameservers_acc_test.go`:

```go
package provider

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/n3integration/terraform-provider-godaddy/api"
)

// TestAccDomainNameservers_live changes the delegation of a real domain. It
// runs only when TF_ACC is exactly "1", GODADDY_API_TOKEN holds a token with
// the domains.domain:read and domains.nameserver:update scopes,
// GODADDY_ACC_DOMAIN names a domain that nothing depends on, and
// GODADDY_ACC_NAMESERVERS lists the nameservers to move it to, separated by
// commas. There are no defaults.
//
// While it runs, the domain is delegated to those nameservers, so the domain
// stops resolving unless they serve its zone. The original nameservers are
// put back at the end, also when a step fails. A run that is killed leaves
// the domain on the test nameservers: put the originals back in GoDaddy's
// console. The test logs them at the start.
//
// It takes a few minutes: GoDaddy shows a change 10 to 20 seconds after
// accepting it, and the test makes two.
func TestAccDomainNameservers_live(t *testing.T) {
	domain, token := os.Getenv("GODADDY_ACC_DOMAIN"), os.Getenv("GODADDY_API_TOKEN")
	targets := canonicalNameservers(strings.FieldsFunc(os.Getenv("GODADDY_ACC_NAMESERVERS"), func(r rune) bool { return r == ',' || r == ' ' }))
	if os.Getenv("TF_ACC") != "1" || domain == "" || token == "" || len(targets) < 2 {
		t.Skip("set TF_ACC=1, GODADDY_API_TOKEN, GODADDY_ACC_DOMAIN and GODADDY_ACC_NAMESERVERS (two or more hostnames, separated by commas) to run the live nameserver test")
	}
	client, err := api.NewClient(DefaultBaseURL, api.Credentials{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	original, err := readNameservers(t.Context(), client, "", domain)
	if err != nil {
		t.Fatalf("reading the nameservers to restore later: %s", err)
	}
	t.Logf("original nameservers of %s, restored at the end: %s", domain, strings.Join(original, ", "))
	if sameNameservers(original, targets) {
		t.Fatalf("%s is already delegated to GODADDY_ACC_NAMESERVERS, so the test would change nothing", domain)
	}
	t.Cleanup(func() {
		_, notices, err := changeNameservers(context.Background(), client, "", domain, original)
		if err != nil {
			t.Errorf("RESTORE FAILED. Set the nameservers of %s back to %s by hand. %s", domain, strings.Join(original, ", "), err)
		}
		for _, n := range notices {
			t.Errorf("restore not confirmed: %s", n.Detail)
		}
	})

	const address = "godaddy_domain_nameservers.acc"
	quoted := make([]string, len(targets))
	for i, ns := range targets {
		quoted[i] = strconv.Quote(ns)
	}
	body := "resource \"godaddy_domain_nameservers\" \"acc\" {\n  domain      = " + strconv.Quote(domain) + "\n  nameservers = [" + strings.Join(quoted, ", ") + "]\n}\n"

	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: map[string]func() (tfprotov5.ProviderServer, error){
			"godaddy": providerserver.NewProtocol5WithError(New("acc")()),
		},
		Steps: []resource.TestStep{
			{
				Config: body,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", domain),
					resource.TestCheckResourceAttr(address, "nameservers.#", strconv.Itoa(len(targets))),
					resource.TestCheckResourceAttr(address, "previous_nameservers.#", strconv.Itoa(len(original))),
					resource.TestCheckTypeSetElemAttr(address, "previous_nameservers.*", original[0]),
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           domain,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"previous_nameservers"},
			},
		},
	})

	// The test case has destroyed the resource. Destroy sends nothing, so
	// the domain must still be on the test nameservers.
	after, err := readNameservers(t.Context(), client, "", domain)
	if err != nil || !sameNameservers(after, targets) {
		t.Errorf("after destroy the nameservers are %v (err = %v), want them left at %v", after, err, targets)
	}
}
```

- [ ] **Step 2: Check that it skips**

Run: `env -u TF_ACC -u GODADDY_ACC_NAMESERVERS go test ./internal/provider -run TestAccDomainNameservers_live -count=1 -v 2>&1 | tail -5`
Expected: `--- SKIP: TestAccDomainNameservers_live` and `ok`.

Do not run it any other way.

- [ ] **Step 3: Lint and commit**

Run: `make lint`
Expected: `0 issues.`

```bash
git add internal/provider/domain_nameservers_acc_test.go
git commit -F - <<'EOF'
test: add a live test for godaddy_domain_nameservers

It moves a real domain to the nameservers named in
GODADDY_ACC_NAMESERVERS and back, so it runs only when that variable,
TF_ACC=1, a token and a domain are all set.

Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>
EOF
```

---

### Task 5: Documentation

**Files:**
- Create: `docs/resources/domain_nameservers.md`
- Modify: `README.md`
- Modify: `docs/index.md`
- Modify: `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md`

- [ ] **Step 1: Write the resource's page**

Create `docs/resources/domain_nameservers.md`:

````markdown
---
page_title: "godaddy_domain_nameservers Resource - terraform-provider-godaddy"
subcategory: "infrastructure"
description: |-
  Sets the nameservers a GoDaddy domain is delegated to.
---

# godaddy_domain_nameservers (Resource)

Sets the nameservers a GoDaddy domain is delegated to. Use it to point a domain registered at
GoDaddy at a DNS host such as Amazon Route 53 or Cloudflare.

~> **This resource does not copy DNS records.** Once the nameservers change, resolvers ask the new
DNS host, and the records stored at GoDaddy are no longer served. Create the zone and its records
at the new host before you apply this resource.

## Example Usage

```terraform
resource "godaddy_domain_nameservers" "example" {
  domain      = "example.org"
  nameservers = ["ns-1.awsdns-01.org", "ns-2.awsdns-02.co.uk"]
}
```

With a hosted zone made in the same configuration:

```terraform
resource "aws_route53_zone" "example" {
  name = "example.org"
}

resource "godaddy_domain_nameservers" "example" {
  domain      = "example.org"
  nameservers = aws_route53_zone.example.name_servers
}
```

## Token scopes

The token needs `domains.domain:read` and `domains.nameserver:update`. It does not need
`domains.dns:update`, which is the scope for records.

A plan only reads, so a token without `domains.nameserver:update` can plan and then fail at apply.
GoDaddy answers a missing scope with HTTP 401, the same as an invalid token, so the error names
both causes.

## What each operation sends

| Operation | Requests |
|---|---|
| Create | `GET /v1/domains/{domain}`. If the nameservers differ: `PATCH /v1/domains/{domain}`, then `GET` until the change shows |
| Read | `GET /v1/domains/{domain}` |
| Update | the same as create |
| Destroy | none |
| Import | `GET /v1/domains/{domain}` |

No request goes to a records path.

## Things to know

- **Create changes the domain.** Every domain already has nameservers, so there is nothing to
  refuse: create replaces them with the ones in the configuration. The plan shows the new values.
  The old ones are kept in `previous_nameservers`.
- **Destroy changes nothing.** There is no such thing as a domain without nameservers, and putting
  the old ones back on destroy could take a working domain offline. Destroy removes the resource
  from state and warns with the nameservers that stay in place. To go back, set `nameservers` to
  the values in `previous_nameservers` and apply.
- **`previous_nameservers` is for going back by hand.** It holds the nameservers found when the
  resource was created and never changes afterwards. It is empty after an import. Replacing the
  resource, for example by changing `domain` or `customer`, records it again. When create finds
  the domain already on the nameservers in the configuration, it equals `nameservers`.
- **A warning when the nameservers are not GoDaddy's.** Create and update warn when none of the
  nameservers ends in `domaincontrol.com`, because the records held at GoDaddy are then no longer
  served. When you are moving DNS to another host, that is what you asked for.
- **An apply takes 20 to 30 seconds, and up to two minutes.** GoDaddy accepts a change at once and
  shows it in its own answers 10 to 20 seconds later. The provider reads every 10 seconds until it
  sees the change, at most 12 times. If it does not see it, the apply still succeeds, with a
  warning: GoDaddy accepted the change. The next plan shows whether it has become visible.
- **Nothing is sent when the nameservers are already right.** A create whose nameservers are the
  ones the domain already has sends no change and does not wait.
- **GoDaddy can refuse.** It refuses fewer than two nameservers, a hostname whose top-level domain
  does not exist, and domains that are not eligible for a change. The error carries GoDaddy's
  message. Whether GoDaddy checks that a nameserver exists or serves the zone is not known.
- **Another run, or the console.** Two resources for one domain in one configuration are applied
  one after the other. A change made by another Terraform run or in GoDaddy's console is not
  guarded against; the next plan shows it as a difference.
- **The registry takes longer.** This resource waits for GoDaddy's API to show the change. The
  registry and resolvers follow later, on their own schedule.
- **Do not also set `nameservers` on `godaddy_domain_record`** for the same domain. The two would
  undo each other.
- **HTTPS only.** The resource refuses to send the token to a `baseurl` that is not HTTPS, unless
  it points at this machine.

## Values must be written in canonical form

Write `domain` and each nameserver in lower case with no trailing dot. A value in another form is
rejected at plan time, or at apply time when the value is not known until then, and the message
gives the form to use. GoDaddy returns nameservers in either case and in any order; the provider
compares them without regard to either.

Some DNS hosts return their nameservers with a trailing dot. Remove it in the configuration:

```terraform
nameservers = [for ns in google_dns_managed_zone.example.name_servers : lower(trimsuffix(ns, "."))]
```

## Import

The import ID is the domain. For a reseller it is `customer/domain`.

```bash
terraform import godaddy_domain_nameservers.example example.org
tofu import godaddy_domain_nameservers.example example.org

terraform import godaddy_domain_nameservers.example 1234/example.org
```

## Schema

### Required

- `domain` (String) The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.
- `nameservers` (Set of String) The hostnames of the nameservers, at least two, in lower case with no trailing dot.

### Optional

- `customer` (String) Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.

### Read-Only

- `id` (String) The domain name.
- `previous_nameservers` (Set of String) The nameservers the domain had when this resource was created, for putting them back by hand. It never changes afterwards, and is empty after an import.
````

The Schema section must agree with the `MarkdownDescription` strings in `domain_nameservers_resource.go`. If you changed one, change the other.

- [ ] **Step 2: README**

In `README.md`, under "Authentication", the list of scopes has two items. Add a third after them:

```markdown
* `domains.nameserver:update`, only if you use `godaddy_domain_nameservers`
```

Directly before the heading `## Domain Record Resource`, add this section:

````markdown
## Domain Nameservers Resource

A `godaddy_domain_nameservers` sets the nameservers a domain is delegated to, for a domain whose
DNS is hosted somewhere other than GoDaddy.

```terraform
resource "godaddy_domain_nameservers" "example" {
  domain      = "example.org"
  nameservers = ["ns-1.awsdns-01.org", "ns-2.awsdns-02.co.uk"]
}
```

It does not copy DNS records: the new nameservers must already serve the zone. Destroying the
resource sends nothing to GoDaddy and leaves the nameservers as they are; the ones found at create
time are kept in `previous_nameservers`. The token needs the `domains.nameserver:update` scope.
The full reference is in
[docs/resources/domain_nameservers.md](docs/resources/domain_nameservers.md).

```bash
terraform import godaddy_domain_nameservers.example example.org
tofu import godaddy_domain_nameservers.example example.org
```

````

- [ ] **Step 3: Provider index**

In `docs/index.md`, in the "Resources" list, add this item directly before the item that starts ``- [`godaddy_domain_record`]``:

```markdown
- [`godaddy_domain_nameservers`](resources/domain_nameservers.md) sets the nameservers a domain is
  delegated to, with `PATCH /v1/domains/{domain}`. It does not touch records, and destroying it
  sends nothing. It needs the `domains.nameserver:update` scope.
```

In the description of the `token` argument, replace ``Requires the `domains.dns:update` and `domains.domain:read` scopes.`` with:

```markdown
Requires the `domains.domain:read` scope, the `domains.dns:update` scope to manage records, and the `domains.nameserver:update` scope to change nameservers.
```

Do not change the description in `internal/provider/provider.go`: it must stay identical to the one in the frozen `plugin/godaddy/provider.go`.

In the "Import" section, replace the paragraph that starts "Both resources can import" with:

```markdown
Every resource can import what already exists, including the records GoDaddy creates by default
on a new domain.
```

In the code block below it, add this line after the `godaddy_dns_record` line:

```bash
terraform import godaddy_domain_nameservers.example example.org
```

Replace the sentence `The import ID of a `godaddy_domain_record` is the domain name.` with:

```markdown
The import ID of a `godaddy_domain_nameservers` and of a `godaddy_domain_record` is the
domain name.
```

Keep it joined to the sentence before it, which ends "resellers.", and re-wrap the paragraph at 100 columns.

- [ ] **Step 4: Spec**

In `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md`:

Under "Resource: `godaddy_domain_nameservers`", "Operations", directly before the paragraph that starts `Waiting: after `SetNameservers` the provider polls`, add:

```markdown
As built, three details differ from the list above. Create and update send no `SetNameservers`
and do not wait when the nameservers read first already equal the requested set: what GoDaddy
answers to a change that changes nothing is not known, and there is nothing to wait for. A
`SetNameservers` that fails returns an error that names the nameservers read before it, because
the change may have been applied although it reported failure. Delete does not check the base URL
or the client, since it sends nothing and refusing would only stop the resource leaving state.

```

Under "Live acceptance tests", replace the item about the nameserver test with:

```markdown
- The nameserver test runs only when `GODADDY_ACC_NAMESERVERS` is also set, to the nameservers to
  move the domain to, separated by commas. It restores the original nameservers at the end.
```

Under "Order of work", change item 6 to:

```markdown
6. `godaddy_domain_nameservers`. Done 2026-11-28.
```

- [ ] **Step 5: Check for names that must not be published**

Run: `git diff main -- . ':!docs/superpowers/plans' | grep '^+' | grep -i -E '[a-z0-9-]+\.(org|com|net|io|dev)\b' | grep -v -i -E 'example\.(org|net|com)|awsdns|domaincontrol\.com|github\.com|anthropic\.com'`
Expected: no output. It looks only at lines this branch adds. Any line it prints names a domain that is not one of the placeholders. Replace it.

- [ ] **Step 6: Commit**

```bash
git add docs/resources/domain_nameservers.md README.md docs/index.md docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md
git commit -F - <<'EOF'
docs: document godaddy_domain_nameservers

A page for the resource, a README section, the provider index, and the
spec brought in line with what was built.

Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>
EOF
```

---

### Task 6: Final check

- [ ] **Step 1: Everything, from clean**

Run:

```bash
go build ./... && go vet ./... && go mod tidy -diff && make lint && go test -race ./... -count=1
```

Expected: no output from `go mod tidy -diff`, `0 issues.`, and four lines starting `ok`.

- [ ] **Step 2: The frozen files are untouched**

Run: `git diff main --stat -- plugin/godaddy api/client.go api/domains.go api/types.go | wc -l`
Expected: `0`.

- [ ] **Step 3: Nothing was pushed**

Run: `git status -sb | head -1`
Expected: the branch name with no `origin/` part, or `[ahead N]`. Do not push.

- [ ] **Step 4: Report**

Say what was built, the result of each command in Step 1, and what is not verified:

- The live test has not been run. Nobody has seen this resource change a real domain. Probe P6 saw the `PATCH` and the delay by hand.
- GoDaddy's answer to a missing `domains.nameserver:update` scope on the `PATCH` was not tested by any probe.
- Whether GoDaddy accepts a `PATCH` whose nameservers are the current ones is not known. The resource avoids sending one.
- HTTP 409 for a domain that is not eligible comes from GoDaddy's API document and was not observed.

## Self-review

Spec coverage, section "Resource: `godaddy_domain_nameservers`" and its tests:

| Requirement | Where |
|---|---|
| Schema: `domain`, `nameservers`, `customer`, `previous_nameservers`, `id` | Task 3 Step 3 |
| Create: read, store previous, set, wait | `changeNameservers`, Task 2; `Create`, Task 3 |
| Lock by `customer/domain` from first read to end of wait | `changeNameservers`; `TestTwoNameserverChangesDoNotInterleave` |
| Read: errors on 401, 403, 404; never removes from state | `TestReadNameservers`; `TestDomainNameservers_readErrorKeepsTheResource` |
| Update: set, wait; previous unchanged | lifecycle test, second step |
| Delete: no request, warning | lifecycle test, after the test case; `TestLeftInPlaceNamesTheNameservers` |
| Import: `domain` or `customer/domain`; `id` is the bare domain; previous empty | lifecycle and customer tests; `importRejectsBadIDs` |
| Poll every 10 s, at most 12, stop on cancel | `TestChangeNameservers` |
| Timeout and poll error: state saved, warning | `TestChangeNameservers`; `timeoutKeepsState` |
| First read after a change not trusted; case and order ignored | `f.lag`; the fake stores upper case, reversed |
| 409 and 422 returned with GoDaddy's message | `a refused change is an error`, one case each for 409, 422 `MISSING_NAME_SERVER` and 422 `INVALID_BODY` |
| Warning when the configured nameservers are not GoDaddy's | `notServedByGoDaddy`; `TestNotServedByGoDaddy`. The call in `change` has no test: the test framework cannot read warnings |
| Canonical form required | `TestDomainNameservers_validation` |
| HTTPS only | `refusesAnUnencryptedBaseURL` |
| `customer` sends the shopper header on the change; customer-prefixed import | `TestDomainNameservers_customer` |
| Drift shows in the plan | lifecycle test, third step |
| Live test, restores at the end | Task 4 |
| Page with example, import IDs, token scopes, the records warning | Task 5 |

Left for step 7 of the spec: the deprecation of `godaddy_domain_record`, the migration guide, `CHANGELOG.md`, `tfplugindocs`, the test matrix, the sweeper, the live-test workflow and the release.
