# godaddy_dns_record Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the `godaddy_dns_record` resource, which manages the DNS records of one type at one name and cannot change any other record, with lint in place first and documentation that explains why it is safer than `godaddy_domain_record`.

**Architecture:** The resource lives in `internal/provider`, the terraform-plugin-framework half of the muxed provider. It is split in two. `dns_record_ops.go` holds everything it does at GoDaddy as plain functions over a `group` value (create, read, update, delete), using the client calls that plan 2 added (`GetRecordGroup`, `ReplaceRecordGroup`, `DeleteRecordGroup`). `dns_record_resource.go` is the Terraform side only: schema, conversion, validation hook, import. Tests run against a fake GoDaddy that holds unrelated records and fails any test whose resource sends a request outside its own type and name.

**Tech Stack:** Go 1.27, terraform-plugin-framework v1.19.0 (protocol 5, through terraform-plugin-mux), terraform-plugin-testing v1.16.0, golangci-lint v2.14.0, Terraform 1.16.0 for the resource tests.

**Spec:** `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md`, step 5 of "Order of work", plus the lint item left over from step 3.

---

> **Status: executed on 2026-11-28**, on branch `feat/godaddy-dns-record`. A final review of the finished branch then changed a few things that this plan does not show: list reads reject an answer that is not a JSON array (`api/records.go`), the live test also manages an SRV group, three tests were tightened, and some documentation wording was narrowed. Where this plan and the repository differ, the repository is right.

## Read this first

**Every code block in this plan was built and run before the plan was written**, in a scratch copy of the repository at commit `1492020`: `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...` and `golangci-lint run ./...` all passed, with Terraform 1.16.0, and the resource tests also passed with OpenTofu 1.13.10. Copy the code as written. If a step fails, the likely cause is a typing slip or a changed dependency, not the design; stop and report it rather than redesigning.

The live acceptance test in Task 8 is the one exception: it compiles and skips cleanly, but it has not been run against GoDaddy.

The plan was then reviewed by Codex, agy and Claude on 2026-11-28. Seventeen changes came out of that review and are in the code and text below; each was rebuilt and rerun the same way. The record is in `.agent-reviews/code-plan-3-godaddy-dns-record-20261128-092510/`, which is not committed.

### Rules for this work

- Work on a branch created from `main`: `git checkout main && git pull && git checkout -b feat/godaddy-dns-record`.
- **Frozen code is not edited.** `plugin/godaddy/*`, `api/client.go`, `api/domains.go` and `api/types.go` serve `godaddy_domain_record`, whose behaviour must not change before 2.0.0. No task touches them. If a step seems to need a change there, stop and report.
- The characterization tests in `plugin/godaddy` must pass unchanged after every task. `go test ./...` runs them.
- Do not push, open a pull request, or tag unless asked. A human reviews and merges.
- The repository is public. Do not write a real domain name, a token, or the name of a secrets vault into any file. Examples use `example.org`, `example.net` and the documentation address ranges (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`, `2001:db8::/32`).
- Terraform must be on `PATH` from Task 7 on (`terraform version`). The resource tests start it.

### What is in scope, and what is not

In scope: lint; `godaddy_dns_record` with its validators, normalisation, tests against a fake server and one live test; its documentation page; the README, index and old-resource pages saying which resource to use and why.

Left for the plan that covers spec step 7, and not to be started here:

- The deprecation message on `godaddy_domain_record`, the migration guide, `CHANGELOG.md`, the README reorganisation, and wiring `tfplugindocs` with `templates/` and `examples/`. The documentation in Task 9 is written by hand in the format `tfplugindocs` produces, so step 7 can move it into templates.
- The test matrix (Terraform 1.5.7, latest Terraform, latest OpenTofu), the manually triggered live-test workflow, and the sweeper for leftover `_tfacc-` records.
- A test that `godaddy_domain_record` still works with a plain-HTTP `baseurl` on a host that is not this machine.

`godaddy_domain_nameservers` is spec step 6 and has its own plan.

### Where this plan departs from the spec, and why

1. **After a successful write, state holds what was written, not what GoDaddy returned.** The spec says that when the read-back differs, the provider saves what GoDaddy returned. Terraform does not allow that: a provider that returns a state different from the plan gets "Provider produced inconsistent result after apply", and on create the resource is marked tainted, which makes the next apply delete the group. So the read-back is used only to warn. State holds the planned values, and the next plan, which always reads first, shows the difference. The user sees the same thing one step later. Task 9 corrects the spec's wording.
2. **The create error prints `terraform import ADDRESS '<id>'`**, not the resource's real address. The framework does not tell a resource its own address.
3. **The error for `NS` and `SOA` does not point at `godaddy_domain_nameservers`**, because that resource does not exist until step 6. Step 6 adds the pointer.
4. **Import rejects an ID that is not in canonical form** (`Example.org/MX/@`). The spec does not say either way. Accepting it would put a value in state that the configuration is not allowed to contain, and the first plan would be a replace.
5. **`api.Client` gains an exported `Unthrottled` method** so tests in another package can talk to a local fake without waiting a second per request. The provider never calls it.
6. **Lint does not report findings in the frozen files.** They cannot be fixed without editing frozen code.
7. **Update does not check the group again after a write that reports failure.** Create does, because a create that worked but reported failure leaves records the next apply refuses to overwrite. A failed update leaves state as it was, and the next plan reads the group and shows what is there. The spec asks for the check on create only.
8. **`ttl` has no upper limit and hostname labels are not checked for a leading or trailing hyphen.** The spec asks for neither, and GoDaddy's maximum TTL was not probed. A value GoDaddy refuses fails one write and changes nothing.
9. **`customer`, when set, must be non-empty, with no space at either end and no `/`.** The spec does not say. An empty string would be stored in state in a form that cannot be imported.

### File structure

| Path | Task | Responsibility |
|---|---|---|
| `.golangci.yml` | 1 | Lint configuration. |
| `Makefile`, `.github/workflows/ci.yml` | 1, 7 | `make lint`; lint job; Terraform for the resource tests. |
| `api/unthrottled.go` | 2 | A client copy without the one-second throttle, for tests. |
| `internal/provider/normalize.go` | 3 | The `group` and `record` types; canonical forms; conversion to and from `api.Record`. |
| `internal/provider/validate.go` | 4 | Everything that can be checked without asking GoDaddy. |
| `internal/provider/safety.go` | 5 | Base URL check, per-group locks, the nameserver warning cache, `providerData`. |
| `internal/provider/fake_godaddy_test.go` | 5 | The fake GoDaddy that polices the resource. |
| `internal/provider/dns_record_ops.go` | 6 | Create, read, update and delete of one group at GoDaddy. |
| `internal/provider/dns_record_resource.go` | 7 | The Terraform resource: schema, conversion, import. |
| `internal/provider/provider.go` | 7 | Changed: builds `providerData`, registers the resource. |
| `main_test.go` | 7 | Changed: the mux serves `godaddy_dns_record`. |
| `mux_resources_test.go` | 7 | Both halves of the provider send the same credential to the same server. |
| `internal/provider/dns_record_acc_test.go` | 8 | One live test, off unless `TF_ACC` and a domain are set. |
| `docs/resources/dns_record.md`, `README.md`, `docs/index.md`, `docs/resources/domain_record.md`, the spec | 9 | Documentation. |

Each `_test.go` file sits beside the file it tests and is created in the same task.

---

### Task 1: Lint

Lint was listed under spec step 3 and was not done. It goes first so that everything after it is written under it.

Today `golangci-lint run ./...` reports 18 findings. Fourteen are in frozen files and are excluded. Four are in files that may be edited and are fixed here.

**Files:**
- Create: `.golangci.yml`
- Modify: `api/request.go:99`, `api/fake_test.go:62`, `api/limiter_test.go:17-18`
- Modify: `Makefile`
- Modify: `.github/workflows/ci.yml`

- [ ] **Step 1: Check the tool version**

Run: `golangci-lint version`
Expected: `golangci-lint has version 2.14.0 ...`. If it is not installed or is another version, install v2.14.0 (`brew install golangci-lint`, or see https://golangci-lint.run/docs/welcome/install/). The configuration below is in the v2 format and does not load in v1.

- [ ] **Step 2: Write the configuration**

Create `.golangci.yml`:

```yaml
# golangci-lint v2 configuration. Run it with `make lint`.
version: "2"
linters:
  default: standard
  exclusions:
    # Frozen code. godaddy_domain_record and the client calls it uses keep
    # their 1.10.0 behaviour until 2.0.0, so findings there are not fixed and
    # not reported. New code lives in internal/provider and in the other api
    # files, and is linted.
    paths:
      - plugin/godaddy
      - api/client.go
      - api/domains.go
      - api/types.go
```

- [ ] **Step 3: Verify the configuration and see the four findings**

Run: `golangci-lint config verify && golangci-lint run ./...`
Expected: `config verify` prints nothing. `run` reports exactly these and exits non-zero:

```
api/fake_test.go:62:16: Error return value of `io.WriteString` is not checked (errcheck)
api/limiter_test.go:17:9: Error return value of `io.Copy` is not checked (errcheck)
api/limiter_test.go:18:17: Error return value of `resp.Body.Close` is not checked (errcheck)
api/request.go:99:23: Error return value of `resp.Body.Close` is not checked (errcheck)
4 issues:
```

If it reports findings under `plugin/godaddy`, `api/client.go`, `api/domains.go` or `api/types.go`, the exclusions did not load; fix the configuration, not those files.

- [ ] **Step 4: Fix the four findings**

In `api/request.go`, in `attempt`, replace

```go
	defer resp.Body.Close()
```

with

```go
	defer func() { _ = resp.Body.Close() }()
```

In `api/fake_test.go`, in `ServeHTTP`, replace

```go
	io.WriteString(w, next.body)
```

with

```go
	_, _ = io.WriteString(w, next.body)
```

In `api/limiter_test.go`, in `get`, replace

```go
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
```

with

```go
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
```

- [ ] **Step 5: Add `make lint`**

In `Makefile`, change the first line from `.PHONY: docs local` to:

```make
.PHONY: docs lint local
```

and add this target immediately before the `local:` target (the recipe line starts with a tab):

```make
lint:
	golangci-lint run ./...

```

- [ ] **Step 6: Add the lint job to CI**

In `.github/workflows/ci.yml`, change the first comment line to:

```yaml
# Runs build, vet, lint, and tests on every pull request and on pushes to main.
```

and insert this job between the `test` job and the `release-config` job, at the same indentation as `release-config:`:

```yaml
  lint:
    runs-on: ubuntu-latest
    steps:
      - name: Checkout
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Set up Go
        uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: '1.27.4'
      - name: Lint
        uses: golangci/golangci-lint-action@ba0d7d2ec06a0ea1cb5fa41b2e4a3ab91d21278a # v9.3.0
        with:
          version: v2.14.0
```

The action is pinned to the commit that the `v9.3.0` tag points at, as the other actions in this file are. `version` is the golangci-lint release it installs, the same one used locally.

- [ ] **Step 7: Verify**

Run: `make lint && go test -count=1 ./api && ruby -ryaml -e 'puts YAML.load_file(".github/workflows/ci.yml")["jobs"].keys.inspect'`
Expected:

```
golangci-lint run ./...
0 issues.
ok  	github.com/n3integration/terraform-provider-godaddy/api	...
["test", "lint", "release-config"]
```

- [ ] **Step 8: Commit**

```bash
git add .golangci.yml Makefile .github/workflows/ci.yml api/request.go api/fake_test.go api/limiter_test.go
git commit -m "chore: add golangci-lint, with frozen code excluded"
```

---

### Task 2: A client without the throttle, for tests

`api.NewClient` gives every client a transport that sends one request a second. That is right for GoDaddy and far too slow for tests that send hundreds of requests to a fake on this machine. The tests in `api` remove the throttle by reaching into unexported fields; tests in `internal/provider` cannot. This adds a small exported way.

**Files:**
- Create: `api/unthrottled.go`
- Test: `api/unthrottled_test.go`

- [ ] **Step 1: Write the failing test**

Create `api/unthrottled_test.go`:

```go
package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUnthrottledClientDoesNotWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	throttled, err := NewClient(srv.URL, Credentials{Token: "unthrottled-test"})
	if err != nil {
		t.Fatal(err)
	}
	c := throttled.Unthrottled()

	start := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := c.GetRecordGroup(context.Background(), "", "example.org", "A", "www"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("three requests took %s; the throttle is still in place", d)
	}
	if throttled.client.Transport == c.client.Transport {
		t.Error("Unthrottled changed nothing: both clients share a transport")
	}
}
```

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./api -run Unthrottled -count=1`
Expected: a build failure containing `throttled.Unthrottled undefined`.

- [ ] **Step 3: Write the implementation**

Create `api/unthrottled.go`:

```go
package api

import "net/http"

// Unthrottled returns a copy of the client that does not wait a second
// between requests. It exists for tests that run against a fake server on
// this machine. The provider never calls it: GoDaddy limits requests per
// credential, and the throttle is what keeps the provider under that limit.
func (c *Client) Unthrottled() *Client {
	clone := *c
	clone.client = &http.Client{
		Timeout:   c.client.Timeout,
		Transport: http.DefaultTransport,
	}
	return &clone
}
```

- [ ] **Step 4: Run it to see it pass**

Run: `go test ./api -count=1 && make lint`
Expected: `ok  	github.com/n3integration/terraform-provider-godaddy/api` and `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add api/unthrottled.go api/unthrottled_test.go
git commit -m "test(api): add a client copy without the throttle for tests against a fake"
```

---

### Task 3: The group type and canonical forms

A `group` is what one `godaddy_dns_record` manages. This file defines it, the canonical form of each kind of value, and the conversion to and from `api.Record`. Terraform does not let a provider store a value that differs from the configuration, so configuration must already be canonical (Task 4 enforces that) and everything read from GoDaddy is converted to canonical form here.

**Files:**
- Create: `internal/provider/normalize.go`
- Test: `internal/provider/normalize_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/provider/normalize_test.go`. The three helpers at the top (`num`, `str`, `apiInt`) are used by every later test file in this package.

```go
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
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/provider -run 'Canonical|FromAPI|ToAPI|SameRecords|GroupIDs' -count=1`
Expected: a build failure listing `undefined: canonicalHost`, `undefined: fromAPI`, `undefined: group` and others.

- [ ] **Step 3: Write the implementation**

Create `internal/provider/normalize.go`:

```go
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
```

- [ ] **Step 4: Run them to see them pass**

Run: `go test ./internal/provider -run 'Canonical|FromAPI|ToAPI|SameRecords|GroupIDs' -count=1 -v 2>&1 | tail -3`
Expected: `PASS` and `ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider`.

- [ ] **Step 5: Commit**

```bash
git add internal/provider/normalize.go internal/provider/normalize_test.go
git commit -m "feat: add the record group type and canonical forms for godaddy_dns_record"
```

---

### Task 4: Validation

Everything here runs without a request, so a mistake shows at `terraform validate` and `plan`, before anything is written. A value that is valid but not in canonical form is rejected with the canonical form in the message.

At plan time a value can be unknown, for example `data` taken from a resource that does not exist yet. `validateKnown` skips what is unknown and still checks everything else, so one unknown value does not hide a wrong type or a missing field. `validateGroup` is the same check with nothing unknown, and runs again before every write.

**Files:**
- Create: `internal/provider/validate.go`
- Test: `internal/provider/validate_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/provider/validate_test.go`:

```go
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
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/provider -run 'Valid|Customer' -count=1`
Expected: a build failure listing `undefined: validateGroup`, `undefined: validateKnown`, `undefined: unknowns`, `undefined: validateIdentity` and `undefined: customerProblem`.

- [ ] **Step 3: Write the implementation**

Create `internal/provider/validate.go`:

```go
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
	}
	return problems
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

	switch g.Type {
	case api.CNameType:
		if len(g.Records) != 1 {
			add("record", "Too many records", "A CNAME group has exactly one record; this one has %d.", len(g.Records))
		}
		if !u.name && g.Name == "@" {
			add("name", "Invalid record name", "A CNAME cannot be at \"@\", the domain itself.")
		}
	case api.SRVType:
		labels := strings.Split(g.Name, ".")
		if !u.name && len(labels) >= 2 && strings.HasPrefix(labels[0], "_") && strings.HasPrefix(labels[1], "_") {
			add("name", "Invalid record name",
				"name %q starts with a service and a protocol. GoDaddy keeps those in their own fields: put %q in service and %q in protocol, and set name to what is left, or to \"@\".",
				g.Name, labels[0], labels[1])
		}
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
```

- [ ] **Step 4: Run them to see them pass**

Run: `go test ./internal/provider -run 'Valid|Customer' -count=1 ; make lint`
Expected: `ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider` from the tests. Until Task 7 wires the resource in, lint may report `unused` for a function that a later task calls (`describe`, `toAPI`, `groupLocks`, `providerData` and the like). That is expected here. Any other finding is not.

- [ ] **Step 5: Commit**

```bash
git add internal/provider/validate.go internal/provider/validate_test.go
git commit -m "feat: add plan-time validation for godaddy_dns_record"
```

---

### Task 5: Safety helpers and the fake GoDaddy

Three small pieces the resource needs, and the fake server that every later test uses.

- `baseURLProblem`: the resource refuses to send the token to a URL that is not HTTPS, unless the host is this machine.
- `keyedMutex` and `groupLocks`: create, update and delete of one group take one lock, so two operations on the same group in one run cannot interleave.
- `nameserverCache`: reads a domain's nameservers once per run, so the resource can warn when they are not GoDaddy's.

The fake is the important part. It starts with eight records that no test owns, of the same types the tests manage. A test names the groups it owns. A write to any other path, the whole-zone list read by anything but an SRV group, or any path the design does not allow is recorded as a violation; `check` fails the test for each violation and if any record the test does not own has changed. This is how the spec's central rule, that no write ever leaves the resource's own path, is enforced.

**Files:**
- Create: `internal/provider/safety.go`
- Create: `internal/provider/fake_godaddy_test.go`
- Test: `internal/provider/safety_test.go`

- [ ] **Step 1: Write the fake**

Create `internal/provider/fake_godaddy_test.go`:

```go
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
	owned       map[string]bool // "TYPE/name" the test's resources may touch
	bystanders  map[string][]api.Record
	replies     map[string][]fakeReply // "METHOD path" to queued replies
	pageSize    int                    // overrides the limit parameter when above zero
	requests    []string               // "METHOD path?query"
	bodies      []string               // parallel to requests
	shopperIDs  []string               // parallel to requests
	violations  []string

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
		answer, _ := json.Marshal(map[string]interface{}{"domain": fakeDomain, "nameServers": f.nameservers})
		return http.StatusOK, string(answer)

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
```

- [ ] **Step 2: Write the failing tests**

Create `internal/provider/safety_test.go`:

```go
package provider

import (
	"context"
	"net/http"
	"testing"
)

func TestBaseURLProblem(t *testing.T) {
	safe := []string{
		"https://api.godaddy.com",
		"https://api.ote-godaddy.com",
		"http://127.0.0.1:8080",
		"http://localhost:8080",
		"http://[::1]:8080",
	}
	for _, u := range safe {
		if p := baseURLProblem(u); p != "" {
			t.Errorf("%s was refused: %s", u, p)
		}
	}
	unsafe := []string{
		"http://api.godaddy.com",
		"http://192.0.2.10",
		"http://localhost.example.org",
		"ftp://api.godaddy.com",
	}
	for _, u := range unsafe {
		if p := baseURLProblem(u); p == "" {
			t.Errorf("%s was accepted", u)
		}
	}
}

func TestNameserverCache(t *testing.T) {
	ctx := context.Background()
	const domainPath = "GET /v1/domains/example.org"

	t.Run("GoDaddy's nameservers, in any case, give no warning", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		cache := &nameserverCache{}
		if cache.servedElsewhere(ctx, f.client(t), "", fakeDomain) {
			t.Error("warned about GoDaddy's own nameservers")
		}
	})

	t.Run("other nameservers warn, and the domain is read once", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		f.nameservers = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
		cache := &nameserverCache{}
		client := f.client(t)
		for i := 0; i < 3; i++ {
			if !cache.servedElsewhere(ctx, client, "", fakeDomain) {
				t.Error("no warning for nameservers that are not GoDaddy's")
			}
		}
		if n := f.count(domainPath); n != 1 {
			t.Errorf("the domain was read %d times, want 1", n)
		}
	})

	t.Run("a failed read gives no warning and is not repeated", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		f.nameservers = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
		f.reply(domainPath, fakeReply{status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")})
		cache := &nameserverCache{}
		client := f.client(t)
		for i := 0; i < 2; i++ {
			if cache.servedElsewhere(ctx, client, "", fakeDomain) {
				t.Error("warned although the domain could not be read")
			}
		}
		if n := f.count(domainPath); n != 1 {
			t.Errorf("the domain was read %d times, want 1", n)
		}
	})
}

func TestKeyedMutexSerialisesOneKeyOnly(t *testing.T) {
	var locks keyedMutex
	unlockA := locks.lock("a")

	other := make(chan struct{})
	go func() {
		locks.lock("b")()
		close(other)
	}()
	<-other // a different key is not blocked

	same := make(chan struct{})
	go func() {
		locks.lock("a")()
		close(same)
	}()
	select {
	case <-same:
		t.Fatal("the same key was locked twice at once")
	default:
	}
	unlockA()
	<-same
}
```

- [ ] **Step 3: Run them to see them fail**

Run: `go test ./internal/provider -run 'BaseURL|NameserverCache|KeyedMutex' -count=1`
Expected: a build failure listing `undefined: baseURLProblem`, `undefined: nameserverCache` and `undefined: keyedMutex`.

- [ ] **Step 4: Write the implementation**

Create `internal/provider/safety.go`:

```go
package provider

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// providerData is what the provider hands to each resource when it is
// configured.
type providerData struct {
	client  *api.Client
	baseURL string

	// nameservers is shared by every resource of one provider instance, so
	// a domain's nameservers are read once per run, not once per resource.
	nameservers *nameserverCache
}

// baseURLProblem returns why raw must not be used as the base URL, or "" if
// it may be. The token goes out with every request, so the URL has to be
// HTTPS. Plain HTTP is allowed only to this machine, which is how the tests
// reach their fake server.
func baseURLProblem(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Sprintf("baseurl %q is not a URL: %s", raw, err)
	}
	if u.Scheme == "https" {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return ""
	}
	return fmt.Sprintf("baseurl is %q, which is not HTTPS. godaddy_dns_record will not send the API token over an unencrypted connection. Use an https:// URL, or remove baseurl to use GoDaddy's production API.", raw)
}

// keyedMutex is a set of locks, one per key, created on first use.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// lock takes the lock for key and returns the function that releases it.
func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*sync.Mutex{}
	}
	l, ok := k.locks[key]
	if !ok {
		l = &sync.Mutex{}
		k.locks[key] = l
	}
	k.mu.Unlock()

	l.Lock()
	return l.Unlock
}

// groupLocks serialises create, update and delete of one record group within
// this process. It does not protect against another Terraform run or a
// change made in GoDaddy's console.
var groupLocks keyedMutex

// goDaddyNameserverSuffix ends the name of every nameserver GoDaddy runs.
const goDaddyNameserverSuffix = ".domaincontrol.com"

// nameserverCache remembers, for each domain, whether its nameservers are
// GoDaddy's.
type nameserverCache struct {
	mu      sync.Mutex
	entries map[string]*nameserverEntry
}

type nameserverEntry struct {
	once      sync.Once
	elsewhere bool
}

// servedElsewhere reports whether the domain's nameservers were read and none
// of them is GoDaddy's. In that case GoDaddy still answers for the zone's
// records, but no resolver asks it. A failed read reports false: the caller
// only uses this to warn, and must not fail because of it.
func (c *nameserverCache) servedElsewhere(ctx context.Context, client *api.Client, customer, domain string) bool {
	key := customer + "/" + strings.ToLower(domain)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*nameserverEntry{}
	}
	entry, ok := c.entries[key]
	if !ok {
		entry = &nameserverEntry{}
		c.entries[key] = entry
	}
	c.mu.Unlock()

	entry.once.Do(func() {
		nameservers, err := client.GetNameservers(ctx, customer, domain)
		if err != nil || len(nameservers) == 0 {
			return
		}
		for _, ns := range nameservers {
			if strings.HasSuffix(canonicalHost(ns), goDaddyNameserverSuffix) {
				return
			}
		}
		entry.elsewhere = true
	})
	return entry.elsewhere
}
```

- [ ] **Step 5: Run them to see them pass**

Run: `go test ./internal/provider -race -count=1 ; make lint`
Expected: `ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider` from the tests. Until Task 7 wires the resource in, lint may report `unused` for a function that a later task calls (`describe`, `toAPI`, `groupLocks`, `providerData` and the like). That is expected here. Any other finding is not.

- [ ] **Step 6: Commit**

```bash
git add internal/provider/safety.go internal/provider/safety_test.go internal/provider/fake_godaddy_test.go
git commit -m "feat: add the base URL check, group locks and nameserver cache, with a policing fake server"
```

---

### Task 6: What the resource does at GoDaddy

Four functions, one per operation. Each sends requests only for its own group. They know nothing about Terraform, which keeps them easy to test directly, including the cases Terraform's test framework cannot show, such as warnings and two operations running at once.

The behaviour, from the spec:

- **Create** reads first and refuses if the group has any record. If the write reports failure, it reads once more; a group that now equals what was sent means the write worked.
- **Read** treats only `200` with an empty array as "gone". `401`, `403` and `404 UNKNOWN_DOMAIN` are errors, so none of them drops the resource from state.
- **Update** is one write.
- **Delete** treats `204`, `404 RECORD_NOT_FOUND` and `404 UNKNOWN_DOMAIN` as success.
- After a successful write, a read-back that fails or differs is a warning, never an error (see departure 1 at the top).

The tests use `409` and `403` for failures on purpose. The client retries `5xx` and `429` with real waits of 2 seconds and more, which would only slow the tests down; plan 2 already tests the retries.

**Files:**
- Create: `internal/provider/dns_record_ops.go`
- Test: `internal/provider/dns_record_ops_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/provider/dns_record_ops_test.go`:

```go
package provider

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

const wwwPath = "/v1/domains/example.org/records/A/www"

func wwwGroup(addresses ...string) group {
	g := group{Domain: fakeDomain, Type: "A", Name: "www", TTL: 3600}
	for _, a := range addresses {
		g.Records = append(g.Records, record{Data: a})
	}
	return g
}

func hasNotice(notices []notice, summary string) bool {
	for _, n := range notices {
		if strings.Contains(n.Summary, summary) {
			return true
		}
	}
	return false
}

func TestCreateGroup(t *testing.T) {
	ctx := context.Background()

	t.Run("reads, writes once to its own path, and reads back", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		notices, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1", "192.0.2.2"))
		if err != nil || len(notices) != 0 {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
		want := []string{"GET " + wwwPath, "PUT " + wwwPath, "GET " + wwwPath}
		if got := f.log(); !reflect.DeepEqual(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
		if got := f.get("A", "www"); len(got) != 2 || got[0].TTL != 3600 {
			t.Errorf("stored = %+v", got)
		}
		f.check(t)
	})

	t.Run("refuses when the group exists and says how to import it", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.set("A", "www", api.Record{Data: "203.0.113.9", TTL: 600})
		_, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err == nil {
			t.Fatal("create succeeded over existing records")
		}
		for _, want := range []string{"203.0.113.9", "terraform import ADDRESS 'example.org/A/www'", "_domainconnect"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error does not contain %q:\n%s", want, err)
			}
		}
		if f.count("PUT "+wwwPath) != 0 {
			t.Error("a write was sent")
		}
		if got := f.get("A", "www"); len(got) != 1 || got[0].Data != "203.0.113.9" {
			t.Errorf("existing records changed: %+v", got)
		}
		f.check(t)
	})

	t.Run("the import ID carries the customer when one is set", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.set("A", "www", api.Record{Data: "203.0.113.9", TTL: 600})
		g := wwwGroup("192.0.2.1")
		g.Customer = "1234"
		_, err := createGroup(ctx, f.client(t), g)
		if err == nil || !strings.Contains(err.Error(), "'1234/example.org/A/www'") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("a write that reports failure but took effect is a success", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.reply("PUT "+wwwPath, fakeReply{status: http.StatusConflict, body: problemJSON("CONFLICT", "try again"), apply: true})
		notices, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err != nil || len(notices) != 0 {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
		f.check(t)
	})

	t.Run("a write that fails and did not take effect is an error", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.reply("PUT "+wwwPath, fakeReply{status: http.StatusConflict, body: problemJSON("CONFLICT", "not eligible")})
		_, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err == nil || !strings.Contains(err.Error(), "may have been written") || !strings.Contains(err.Error(), "CONFLICT") {
			t.Fatalf("err = %v", err)
		}
		if got := f.get("A", "www"); len(got) != 0 {
			t.Errorf("group exists: %+v", got)
		}
		f.check(t)
	})

	t.Run("a read-back that differs is a warning, not an error", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.reply("GET "+wwwPath,
			fakeReply{apply: true, status: http.StatusOK, body: "[]"},
			fakeReply{apply: true, status: http.StatusOK, body: `[{"data":"192.0.2.99","ttl":3600}]`})
		notices, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if !hasNotice(notices, "different from what was written") || !strings.Contains(notices[0].Detail, "192.0.2.99") {
			t.Errorf("notices = %+v", notices)
		}
	})

	t.Run("a read-back that fails is a warning, not an error", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.reply("GET "+wwwPath,
			fakeReply{apply: true, status: http.StatusOK, body: "[]"},
			fakeReply{status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")})
		notices, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if !hasNotice(notices, "Could not confirm the write") {
			t.Errorf("notices = %+v", notices)
		}
	})

	t.Run("a domain with no zone is an error that names both causes", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		g := wwwGroup("192.0.2.1")
		g.Domain = "elsewhere.example"
		_, err := createGroup(ctx, f.client(t), g)
		if err == nil || !strings.Contains(err.Error(), "not registered at GoDaddy") || !strings.Contains(err.Error(), "hosted elsewhere") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestReadGroup(t *testing.T) {
	ctx := context.Background()

	t.Run("returns the records in canonical form", func(t *testing.T) {
		f := newFakeGoDaddy(t, "AAAA/www")
		f.set("AAAA", "www", api.Record{Data: "2001:0DB8:0000:0000:0000:0000:0000:0001", TTL: 600})
		identity := group{Domain: fakeDomain, Type: "AAAA", Name: "www"}
		got, gone, notices, err := readGroup(ctx, f.client(t), identity)
		if err != nil || gone || len(notices) != 0 {
			t.Fatalf("gone = %v, notices = %v, err = %v", gone, notices, err)
		}
		if got.TTL != 600 || len(got.Records) != 1 || got.Records[0].Data != "2001:db8::1" {
			t.Errorf("got %+v", got)
		}
		f.check(t)
	})

	t.Run("an empty answer means the group is gone", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		_, gone, _, err := readGroup(ctx, f.client(t), wwwGroup())
		if err != nil || !gone {
			t.Fatalf("gone = %v, err = %v", gone, err)
		}
	})

	t.Run("mixed TTLs store the lowest and warn", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600}, api.Record{Data: "192.0.2.2", TTL: 600})
		got, _, notices, err := readGroup(ctx, f.client(t), wwwGroup())
		if err != nil {
			t.Fatal(err)
		}
		if got.TTL != 600 {
			t.Errorf("TTL = %d, want 600", got.TTL)
		}
		if !hasNotice(notices, "different TTLs") || !strings.Contains(notices[0].Detail, "600, 3600") {
			t.Errorf("notices = %+v", notices)
		}
	})

	for name, reply := range map[string]fakeReply{
		"a bad token":                 {status: http.StatusUnauthorized},
		"a domain in another account": {status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "Authenticated user is not allowed access")},
		"a domain with no zone":       {status: http.StatusNotFound, body: problemJSON("UNKNOWN_DOMAIN", "no zone")},
	} {
		t.Run(name+" is an error, never a missing group", func(t *testing.T) {
			f := newFakeGoDaddy(t, "A/www")
			f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600})
			f.reply("GET "+wwwPath, reply)
			_, gone, _, err := readGroup(ctx, f.client(t), wwwGroup())
			if err == nil || gone {
				t.Fatalf("gone = %v, err = %v", gone, err)
			}
		})
	}
}

func TestUpdateGroup(t *testing.T) {
	ctx := context.Background()
	f := newFakeGoDaddy(t, "A/www")
	f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600})

	g := wwwGroup("192.0.2.7", "192.0.2.8")
	g.TTL = 600
	notices, err := updateGroup(ctx, f.client(t), g)
	if err != nil || len(notices) != 0 {
		t.Fatalf("err = %v, notices = %v", err, notices)
	}
	want := []string{"PUT " + wwwPath, "GET " + wwwPath}
	if got := f.log(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	if got := f.get("A", "www"); len(got) != 2 || got[0].TTL != 600 {
		t.Errorf("stored = %+v", got)
	}
	f.check(t)
}

func TestDeleteGroup(t *testing.T) {
	ctx := context.Background()

	t.Run("deletes its own group with one request", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600})
		notices, err := deleteGroup(ctx, f.client(t), wwwGroup())
		if err != nil || len(notices) != 0 {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
		if got := f.log(); !reflect.DeepEqual(got, []string{"DELETE " + wwwPath}) {
			t.Errorf("requests = %v", got)
		}
		if got := f.get("A", "www"); len(got) != 0 {
			t.Errorf("group still exists: %+v", got)
		}
		f.check(t)
	})

	t.Run("a group that is already gone counts as deleted", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		notices, err := deleteGroup(ctx, f.client(t), wwwGroup())
		if err != nil || len(notices) != 0 {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
	})

	t.Run("a domain with no zone counts as deleted, with a warning", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		g := wwwGroup()
		g.Domain = "elsewhere.example"
		notices, err := deleteGroup(ctx, f.client(t), g)
		if err != nil || !hasNotice(notices, "no DNS zone") {
			t.Fatalf("err = %v, notices = %v", err, notices)
		}
	})

	for name, reply := range map[string]fakeReply{
		"a 404 with another code":     {status: http.StatusNotFound, body: problemJSON("NOT_FOUND", "what")},
		"a bad token":                 {status: http.StatusUnauthorized},
		"a domain in another account": {status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")},
	} {
		t.Run(name+" is an error", func(t *testing.T) {
			f := newFakeGoDaddy(t, "A/www")
			f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600})
			f.reply("DELETE "+wwwPath, reply)
			if _, err := deleteGroup(ctx, f.client(t), wwwGroup()); err == nil {
				t.Fatal("delete reported success")
			}
		})
	}
}

// A CAA group round-trips, and flags 0 reaches the wire.
func TestCAAGroupRoundTrips(t *testing.T) {
	ctx := context.Background()
	f := newFakeGoDaddy(t, "CAA/@")
	g := group{Domain: fakeDomain, Type: "CAA", Name: "@", TTL: 3600, Records: []record{
		{Data: "letsencrypt.org", Flags: num(0), Tag: str("issue")},
		{Data: "mailto:security@example.org", Flags: num(128), Tag: str("iodef")},
	}}
	if notices, err := createGroup(ctx, f.client(t), g); err != nil || len(notices) != 0 {
		t.Fatalf("err = %v, notices = %v", err, notices)
	}
	if body := f.bodies[1]; !strings.Contains(body, `"flags":0`) || !strings.Contains(body, `"tag":"issue"`) {
		t.Errorf("PUT body = %s", body)
	}
	got, _, _, err := readGroup(ctx, f.client(t), group{Domain: fakeDomain, Type: "CAA", Name: "@"})
	if err != nil || !sameRecords(got.Records, g.Records) {
		t.Errorf("read back %+v, err = %v", got.Records, err)
	}
	f.check(t)
}

// One SRV resource manages every SRV record at its name. It is written at
// the plain name and read from the whole-zone list, across pages.
func TestSRVGroupIsWrittenAtTheNameAndReadFromTheZoneList(t *testing.T) {
	ctx := context.Background()
	f := newFakeGoDaddy(t, "SRV/@")
	f.pageSize = 3
	g := group{Domain: fakeDomain, Type: "SRV", Name: "@", TTL: 3600, Records: []record{
		{Data: "sip.example.net", Priority: num(1), Weight: num(10), Port: num(5060), Service: str("_sip"), Protocol: str("_tcp")},
		{Data: "xmpp.example.net", Priority: num(5), Weight: num(0), Port: num(5222), Service: str("_xmpp-client"), Protocol: str("_tcp")},
	}}
	if notices, err := createGroup(ctx, f.client(t), g); err != nil || len(notices) != 0 {
		t.Fatalf("err = %v, notices = %v", err, notices)
	}
	got, gone, _, err := readGroup(ctx, f.client(t), group{Domain: fakeDomain, Type: "SRV", Name: "@"})
	if err != nil || gone || !sameRecords(got.Records, g.Records) {
		t.Fatalf("read back %+v, gone = %v, err = %v", got.Records, gone, err)
	}

	if n := f.count("PUT /v1/domains/example.org/records/SRV/@"); n != 1 {
		t.Errorf("%d writes at the plain name, want 1", n)
	}
	pages := 0
	for _, r := range f.log() {
		switch {
		case strings.HasPrefix(r, "GET /v1/domains/example.org/records?"):
			pages++
		case strings.Contains(r, "/records/SRV/_"), strings.HasSuffix(r, "/records/SRV"), strings.Contains(r, "/records/SRV?"):
			t.Errorf("request to a path the design forbids: %s", r)
		}
	}
	// Ten records in pages of three: no single page holds the zone.
	if pages < 6 {
		t.Errorf("the zone list was read in only %d requests; it must be read page by page", pages)
	}
	f.check(t)
}

// A delete and a create of one group, started together, do not interleave:
// the delete waits until the create has finished.
func TestCreateAndDeleteOfOneGroupDoNotInterleave(t *testing.T) {
	ctx := context.Background()
	f := newFakeGoDaddy(t, "A/www")
	client := f.client(t)

	writeStarted := make(chan struct{})
	release := make(chan struct{})
	f.before = func(method, _ string) {
		if method == http.MethodPut {
			close(writeStarted)
			<-release
		}
	}

	createDone := make(chan error, 1)
	go func() {
		_, err := createGroup(ctx, client, wwwGroup("192.0.2.1"))
		createDone <- err
	}()
	<-writeStarted

	deleteDone := make(chan error, 1)
	go func() {
		_, err := deleteGroup(ctx, client, wwwGroup())
		deleteDone <- err
	}()

	// The create is held in the middle of its write. Give the delete time
	// to send its request if nothing is stopping it.
	time.Sleep(200 * time.Millisecond)
	if n := f.count("DELETE " + wwwPath); n != 0 {
		t.Errorf("the delete was sent while the create was still running")
	}
	close(release)

	if err := <-createDone; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := <-deleteDone; err != nil {
		t.Fatalf("delete: %v", err)
	}
	want := []string{"GET " + wwwPath, "PUT " + wwwPath, "GET " + wwwPath, "DELETE " + wwwPath}
	if got := f.log(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	f.check(t)
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/provider -run 'Group|CAA|SRV|Interleave' -count=1`
Expected: a build failure listing `undefined: createGroup`, `undefined: readGroup`, `undefined: updateGroup`, `undefined: deleteGroup` and `undefined: notice`.

- [ ] **Step 3: Write the implementation**

Create `internal/provider/dns_record_ops.go`:

```go
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// This file is everything godaddy_dns_record does at GoDaddy. Each function
// sends requests only for its own group: the records of one type at one name.
// No function here writes anywhere else, and the tests run against a fake
// server that fails them if one ever does.

// notice is a warning for the user. It does not stop the operation.
type notice struct {
	Summary string
	Detail  string
}

// createGroup writes a group that must not exist yet.
//
// It reads first and refuses if GoDaddy already has records of this type at
// this name, so nothing is overwritten that the user has not seen. Those
// records have to be imported.
func createGroup(ctx context.Context, client *api.Client, want group) ([]notice, error) {
	unlock := groupLocks.lock(want.lockKey())
	defer unlock()

	existing, err := client.GetRecordGroup(ctx, want.Customer, want.Domain, want.Type, want.Name)
	if err != nil {
		return nil, explain(want, err)
	}
	if len(existing) > 0 {
		found, _ := fromAPI(want.Type, existing)
		return nil, fmt.Errorf(`GoDaddy already has %s records at %q in %s:

%s

godaddy_dns_record does not overwrite records it did not create. To manage these records, import them:

  terraform import ADDRESS '%s'

where ADDRESS is the address of this resource, such as godaddy_dns_record.example. Then plan, and change the configuration until the plan shows what you intend.

A new GoDaddy domain comes with default records: an A record at "@", and CNAME records at "www" and "_domainconnect". They must be imported in the same way before they can be managed`,
			want.Type, want.Name, want.Domain, describe(found), want.importID())
	}

	if writeErr := client.ReplaceRecordGroup(ctx, want.Customer, want.Domain, want.Type, want.Name, toAPI(want)); writeErr != nil {
		// A write can take effect and still report failure, for example
		// when the response is lost. If the group now holds exactly what
		// was sent, the write worked. Without this check those records
		// would exist at GoDaddy but not in state, and the next apply
		// would refuse to create them.
		if after, readErr := client.GetRecordGroup(ctx, want.Customer, want.Domain, want.Type, want.Name); readErr == nil && matches(want, after) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w. The group may have been written. If %s records now exist at %q, import them with ID %s", explain(want, writeErr), want.Type, want.Name, want.importID())
	}
	return readBack(ctx, client, want), nil
}

// readGroup reads a group. gone is true when GoDaddy has no records of this
// type at this name. An error never means the group is gone: a bad token, a
// domain in another account and a domain with no zone all return an error,
// so that none of them drops the resource from state.
func readGroup(ctx context.Context, client *api.Client, identity group) (got group, gone bool, notices []notice, err error) {
	returned, err := client.GetRecordGroup(ctx, identity.Customer, identity.Domain, identity.Type, identity.Name)
	if err != nil {
		return group{}, false, nil, explain(identity, err)
	}
	if len(returned) == 0 {
		return group{}, true, nil, nil
	}

	got = identity
	var ttls []int64
	got.Records, ttls = fromAPI(identity.Type, returned)
	got.TTL = ttls[0]
	if len(ttls) > 1 {
		notices = append(notices, notice{
			"Records in this group have different TTLs",
			fmt.Sprintf("The %s records at %q in %s have TTLs %s. godaddy_dns_record keeps one TTL for a group, so state holds the lowest, %d. The records keep their separate TTLs until this resource next writes the group.",
				identity.Type, identity.Name, identity.Domain, joinInts(ttls), got.TTL),
		})
	}
	return got, false, notices, nil
}

// updateGroup replaces the group's records in one call. The group goes from
// the old set to the new set with no state in between.
func updateGroup(ctx context.Context, client *api.Client, want group) ([]notice, error) {
	unlock := groupLocks.lock(want.lockKey())
	defer unlock()

	if err := client.ReplaceRecordGroup(ctx, want.Customer, want.Domain, want.Type, want.Name, toAPI(want)); err != nil {
		return nil, explain(want, err)
	}
	return readBack(ctx, client, want), nil
}

// deleteGroup removes the group. A group that is already gone counts as
// deleted, and so does a domain GoDaddy holds no zone for: there is nothing
// left to remove, and an error would make the resource impossible to destroy.
func deleteGroup(ctx context.Context, client *api.Client, g group) ([]notice, error) {
	unlock := groupLocks.lock(g.lockKey())
	defer unlock()

	err := client.DeleteRecordGroup(ctx, g.Customer, g.Domain, g.Type, g.Name)
	switch {
	case err == nil, api.IsRecordNotFound(err):
		return nil, nil
	case api.IsUnknownDomain(err):
		return []notice{{
			"GoDaddy holds no DNS zone for this domain",
			fmt.Sprintf("GoDaddy has no zone for %s, so there was nothing to delete. The resource has been removed from state.", g.Domain),
		}}, nil
	default:
		return nil, explain(g, err)
	}
}

// readBack reads a group straight after a successful write and reports
// anything unexpected as a warning. It never fails the operation: the write
// has happened, so state must be saved. State holds what was written, and
// the next plan reads the group again and shows any difference.
func readBack(ctx context.Context, client *api.Client, want group) []notice {
	returned, err := client.GetRecordGroup(ctx, want.Customer, want.Domain, want.Type, want.Name)
	if err != nil {
		return []notice{{
			"Could not confirm the write",
			fmt.Sprintf("GoDaddy accepted the write to %s, but reading the group back failed: %s. State holds the values that were written. The next plan reads the group again.", want.id(), err),
		}}
	}
	if matches(want, returned) {
		return nil
	}
	got, ttls := fromAPI(want.Type, returned)
	return []notice{{
		"GoDaddy returned something different from what was written",
		fmt.Sprintf("Written to %s, with TTL %d:\n%s\n\nRead back, with TTL %s:\n%s\n\nState holds what was written. The next plan will show the difference.",
			want.id(), want.TTL, describe(want.Records), joinInts(ttls), describe(got)),
	}}
}

// matches reports whether what GoDaddy returned is exactly the group want
// describes.
func matches(want group, returned []api.Record) bool {
	got, ttls := fromAPI(want.Type, returned)
	return len(ttls) == 1 && ttls[0] == want.TTL && sameRecords(got, want.Records)
}

// explain adds what the user needs to know to an error from GoDaddy.
func explain(g group, err error) error {
	if api.IsUnknownDomain(err) {
		return fmt.Errorf("GoDaddy holds no DNS zone for %s. Either the domain is not registered at GoDaddy, or its DNS has been hosted elsewhere for long enough that GoDaddy keeps no zone file for it. (%w)", g.Domain, err)
	}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
		return fmt.Errorf("%w. The domain %s may belong to another GoDaddy account", err, g.Domain)
	}
	return err
}

func joinInts(values []int64) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, ", ")
}
```

- [ ] **Step 4: Run them to see them pass**

Run: `go test ./internal/provider -race -count=1 ; make lint`
Expected: `ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider` from the tests. Until Task 7 wires the resource in, lint may report `unused` for a function that a later task calls (`describe`, `toAPI`, `groupLocks`, `providerData` and the like). That is expected here. Any other finding is not.

- [ ] **Step 5: Prove the lock test can fail**

A test that cannot fail proves nothing. In `deleteGroup` in `dns_record_ops.go`, temporarily delete these two lines:

```go
	unlock := groupLocks.lock(g.lockKey())
	defer unlock()
```

Run: `go test ./internal/provider -run Interleave -count=1`
Expected: `FAIL`, with `the delete was sent while the create was still running`.

Put the two lines back. Run the same command again.
Expected: `ok`. Then confirm all three locks are in place: `grep -c "groupLocks.lock" internal/provider/dns_record_ops.go` prints `3`.

- [ ] **Step 6: Commit**

```bash
git add internal/provider/dns_record_ops.go internal/provider/dns_record_ops_test.go
git commit -m "feat: add create, read, update and delete of one record group"
```

---

### Task 7: The resource

The Terraform side: schema, conversion between Terraform's values and a `group`, the validation and plan hooks, import, and registration with the provider. Protocol 5 has no nested attributes, so the values are a `record` block.

**Files:**
- Create: `internal/provider/dns_record_resource.go`
- Modify: `internal/provider/provider.go`
- Modify: `main_test.go`
- Create: `mux_resources_test.go`
- Modify: `go.mod`, `go.sum`
- Modify: `.github/workflows/ci.yml`
- Test: `internal/provider/dns_record_resource_test.go`

- [ ] **Step 1: Check Terraform is available**

Run: `terraform version`
Expected: `Terraform v1.16.0` or later. The tests in this task start it. If it is missing, install it before going on. One test uses the built-in `terraform_data` resource, which needs Terraform 1.4 or later.

- [ ] **Step 2: Add the test dependency**

Run: `go get github.com/hashicorp/terraform-plugin-testing@v1.16.0`
Expected: `go: added github.com/hashicorp/terraform-plugin-testing v1.16.0` (it also upgrades `agext/levenshtein`, `terraform-svchost` and `oklog/run`, which are indirect).

Do not run `go mod tidy` yet. Nothing imports the module until Step 3, and tidy would remove it. Step 5 runs it, once the test files import the module.

- [ ] **Step 3: Write the failing tests**

Create `internal/provider/dns_record_resource_test.go`. `resource.UnitTest` runs without `TF_ACC`; it still needs the Terraform binary.

```go
package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/n3integration/terraform-provider-godaddy/api"
)

// These tests drive the resource through a real Terraform binary, which
// must be on PATH. GoDaddy is the fake in fake_godaddy_test.go. Every test
// ends with fake.check, which fails it if the resource sent a request
// outside its own group or changed a record it does not own.

// testProviders serves the framework provider with a client that does not
// wait a second between requests.
func testProviders() map[string]func() (tfprotov5.ProviderServer, error) {
	unthrottled := func(baseURL string, creds api.Credentials) (*api.Client, error) {
		client, err := api.NewClient(baseURL, creds)
		if err != nil {
			return nil, err
		}
		return client.Unthrottled(), nil
	}
	return map[string]func() (tfprotov5.ProviderServer, error){
		"godaddy": providerserver.NewProtocol5WithError(&godaddyProvider{version: "test", newClient: unthrottled}),
	}
}

// config returns a configuration: the provider pointed at baseURL, then body.
func config(baseURL, body string) string {
	return fmt.Sprintf("provider \"godaddy\" {\n  token   = \"tok\"\n  baseurl = %q\n}\n\n%s\n", baseURL, body)
}

// phrase matches text in an error message. Terraform wraps long messages,
// so the words may be separated by a line break and indentation.
func phrase(text string) *regexp.Regexp {
	words := strings.Fields(text)
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(strings.Join(words, `\s+`))
}

func expectAction(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)},
	}
}

const mxConfig = `
resource "godaddy_dns_record" "mx" {
  domain = "example.org"
  type   = "MX"
  name   = "@"

  record {
    data     = "mx1.example.net"
    priority = 10
  }
  record {
    data     = "mx2.example.net"
    priority = 20
  }
}`

func TestDNSRecord_lifecycle(t *testing.T) {
	f := newFakeGoDaddy(t, "MX/@", "MX/mail")
	const address = "godaddy_dns_record.mx"

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				// Create.
				Config:           config(f.URL, mxConfig),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionCreate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "example.org/MX/@"),
					resource.TestCheckResourceAttr(address, "ttl", "3600"),
					resource.TestCheckResourceAttr(address, "record.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(address, "record.*", map[string]string{"data": "mx1.example.net", "priority": "10"}),
					resource.TestCheckNoResourceAttr(address, "customer"),
					func(*terraform.State) error {
						if got := f.get("MX", "@"); len(got) != 2 || got[0].TTL != 3600 {
							return fmt.Errorf("GoDaddy holds %+v", got)
						}
						return nil
					},
				),
			},
			{
				// A change to the TTL and to one value is an update in place.
				Config: config(f.URL, strings.NewReplacer(
					`name   = "@"`, "name   = \"@\"\n  ttl    = 600",
					"mx2.example.net", "mx3.example.net",
				).Replace(mxConfig)),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "ttl", "600"),
					resource.TestCheckTypeSetElemNestedAttrs(address, "record.*", map[string]string{"data": "mx3.example.net", "priority": "20"}),
				),
			},
			{
				// Import gives the same state as create.
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "example.org/MX/@",
				ImportStateVerify: true,
			},
			{
				// A change to the name is a replace: the old group is
				// deleted and the new one created.
				Config:           config(f.URL, strings.Replace(mxConfig, `name   = "@"`, `name   = "mail"`, 1)),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionReplace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "example.org/MX/mail"),
					func(*terraform.State) error {
						if got := f.get("MX", "@"); len(got) != 0 {
							return fmt.Errorf("the old group was not deleted: %+v", got)
						}
						if got := f.get("MX", "mail"); len(got) != 2 {
							return fmt.Errorf("the new group holds %+v", got)
						}
						return nil
					},
				),
			},
		},
	})

	// The test framework destroys what is left.
	if got := f.get("MX", "mail"); len(got) != 0 {
		t.Errorf("destroy left %+v", got)
	}
	f.check(t)
}

const wwwConfig = `
resource "godaddy_dns_record" "www" {
  domain = "example.org"
  type   = "A"
  name   = "www"
  ttl    = 600

  record {
    data = "192.0.2.1"
  }
}`

// A change made outside Terraform shows in the next plan and is put right by
// the next apply.
func TestDNSRecord_drift(t *testing.T) {
	f := newFakeGoDaddy(t, "A/www")
	const address = "godaddy_dns_record.www"
	body := config(f.URL, strings.Replace(wwwConfig, "  record {\n", "  record {\n    data = \"192.0.2.2\"\n  }\n  record {\n", 1))
	first := api.Record{Data: "192.0.2.1", TTL: 600}
	second := api.Record{Data: "192.0.2.2", TTL: 600}

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: body,
				Check:  resource.TestCheckResourceAttr(address, "record.#", "2"),
			},
			{
				// A record added outside Terraform is removed again.
				PreConfig:        func() { f.set("A", "www", first, second, api.Record{Data: "203.0.113.66", TTL: 600}) },
				Config:           body,
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionUpdate),
				Check: func(*terraform.State) error {
					if got := f.get("A", "www"); len(got) != 2 {
						return fmt.Errorf("after apply GoDaddy holds %+v", got)
					}
					return nil
				},
			},
			{
				// A group deleted outside Terraform is planned for creation.
				PreConfig:        func() { f.set("A", "www") },
				Config:           body,
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionCreate),
			},
			{
				// Mixed TTLs: state holds the lowest. That is the configured
				// TTL here, so there is nothing to change.
				PreConfig: func() {
					f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600}, second)
				},
				Config:   body,
				PlanOnly: true,
			},
			{
				// Mixed TTLs whose lowest is not the configured TTL are a
				// change: the group is written with one TTL.
				PreConfig: func() {
					f.set("A", "www", api.Record{Data: "192.0.2.1", TTL: 3600}, api.Record{Data: "192.0.2.2", TTL: 7200})
				},
				Config:           body,
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionUpdate),
				Check: func(*terraform.State) error {
					for _, r := range f.get("A", "www") {
						if r.TTL != 600 {
							return fmt.Errorf("after apply %s has TTL %d, want 600", r.Data, r.TTL)
						}
					}
					return nil
				},
			},
		},
	})
	f.check(t)
}

// An AAAA record that GoDaddy returns in long upper-case form is the same
// record, and plans no change.
func TestDNSRecord_longFormIPv6IsNotDrift(t *testing.T) {
	f := newFakeGoDaddy(t, "AAAA/www")
	body := `
resource "godaddy_dns_record" "www6" {
  domain = "example.org"
  type   = "AAAA"
  name   = "www"

  record {
    data = "2001:db8::1"
  }
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{Config: config(f.URL, body)},
			{
				PreConfig: func() {
					f.set("AAAA", "www", api.Record{Data: "2001:0DB8:0000:0000:0000:0000:0000:0001", TTL: 3600})
				},
				Config:   config(f.URL, body),
				PlanOnly: true,
			},
		},
	})
	f.check(t)
}

// A reseller imports with customer/domain/type/name. The customer lands in
// state and goes out as the X-Shopper-Id header.
func TestDNSRecord_importWithCustomer(t *testing.T) {
	f := newFakeGoDaddy(t, "TXT/_dmarc")
	f.set("TXT", "_dmarc", api.Record{Data: "v=DMARC1; p=none", TTL: 3600})
	const address = "godaddy_dns_record.dmarc"
	body := `
resource "godaddy_dns_record" "dmarc" {
  domain   = "example.org"
  type     = "TXT"
  name     = "_dmarc"
  customer = "1234"

  record {
    data = "v=DMARC1; p=none"
  }
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config:             config(f.URL, body),
				ResourceName:       address,
				ImportState:        true,
				ImportStateId:      "1234/example.org/TXT/_dmarc",
				ImportStatePersist: true,
			},
			{
				// The imported state matches the configuration.
				Config:   config(f.URL, body),
				PlanOnly: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "example.org/TXT/_dmarc"),
					resource.TestCheckResourceAttr(address, "customer", "1234"),
				),
			},
		},
	})

	f.mu.Lock()
	for i, request := range f.requests {
		if f.shopperIDs[i] != "1234" {
			t.Errorf("%s was sent with X-Shopper-Id %q, want 1234", request, f.shopperIDs[i])
		}
	}
	f.mu.Unlock()
	f.check(t)
}

// CAA and SRV carry extra fields. Each group is created, read back with an
// empty plan, and destroyed.
func TestDNSRecord_caaAndSRV(t *testing.T) {
	f := newFakeGoDaddy(t, "CAA/@", "SRV/@")
	f.pageSize = 4
	body := `
resource "godaddy_dns_record" "caa" {
  domain = "example.org"
  type   = "CAA"
  name   = "@"

  record {
    data  = "letsencrypt.org"
    flags = 0
    tag   = "issue"
  }
  record {
    data  = "letsencrypt.org"
    flags = 0
    tag   = "issuewild"
  }
}

resource "godaddy_dns_record" "srv" {
  domain = "example.org"
  type   = "SRV"
  name   = "@"

  record {
    data     = "sip.example.net"
    priority = 1
    weight   = 0
    port     = 5060
    service  = "_sip"
    protocol = "_tcp"
  }
  record {
    data     = "xmpp.example.net"
    priority = 5
    weight   = 0
    port     = 5222
    service  = "_xmpp-client"
    protocol = "_tcp"
  }
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(f.URL, body),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("godaddy_dns_record.caa", "record.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs("godaddy_dns_record.caa", "record.*", map[string]string{"flags": "0", "tag": "issuewild"}),
					resource.TestCheckResourceAttr("godaddy_dns_record.srv", "record.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs("godaddy_dns_record.srv", "record.*", map[string]string{"service": "_xmpp-client", "port": "5222", "weight": "0"}),
				),
			},
		},
	})

	for i, request := range f.log() {
		if request == "PUT /v1/domains/example.org/records/CAA/@" && !strings.Contains(f.bodies[i], `"flags":0`) {
			t.Errorf("CAA was written without flags 0: %s", f.bodies[i])
		}
		if strings.Contains(request, "/records/SRV/_") || strings.HasSuffix(request, "/records/SRV") {
			t.Errorf("request to a path the design forbids: %s", request)
		}
	}
	if n := f.count("PUT /v1/domains/example.org/records/SRV/@"); n != 1 {
		t.Errorf("the SRV group was written %d times, want 1", n)
	}
	f.check(t)
}

func TestDNSRecord_createRefusesExistingRecords(t *testing.T) {
	f := newFakeGoDaddy(t, "A/www")
	f.set("A", "www", api.Record{Data: "203.0.113.9", TTL: 600})

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config:      config(f.URL, wwwConfig),
				ExpectError: phrase(`terraform import ADDRESS 'example.org/A/www'`),
			},
		},
	})

	if got := f.get("A", "www"); len(got) != 1 || got[0].Data != "203.0.113.9" {
		t.Errorf("the existing records were changed: %+v", got)
	}
	if n := f.count("PUT /v1/domains/example.org/records/A/www"); n != 0 {
		t.Errorf("%d writes were sent", n)
	}
	f.check(t)
}

// Two resources that declare one group cannot both be created.
func TestDNSRecord_twoResourcesForOneGroup(t *testing.T) {
	f := newFakeGoDaddy(t, "A/www")
	second := strings.Replace(strings.Replace(wwwConfig, `"www" {`, `"again" {`, 1), "192.0.2.1", "192.0.2.2", 1)

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config:      config(f.URL, wwwConfig+second),
				ExpectError: phrase(`GoDaddy already has A records at "www"`),
			},
		},
	})
	if n := f.count("PUT /v1/domains/example.org/records/A/www"); n != 1 {
		t.Errorf("%d writes were sent, want 1: only one of the two resources may write", n)
	}
	f.check(t)
}

// Validation is wired to the resource and runs before any request.
func TestDNSRecord_validation(t *testing.T) {
	f := newFakeGoDaddy(t)
	body := func(recordType, name, record string) string {
		return fmt.Sprintf("resource \"godaddy_dns_record\" \"x\" {\n  domain = \"example.org\"\n  type   = %q\n  name   = %q\n  record {\n%s\n  }\n}", recordType, name, record)
	}
	const unknownData = "resource \"terraform_data\" \"later\" {\n  input = \"192.0.2.1\"\n}\n\n"
	cases := []struct {
		name string
		body string
		want string
	}{
		{"upper-case name", body("A", "WWW", `data = "192.0.2.1"`), `as "www"`},
		{"trailing dot", body("CNAME", "www", `data = "target.example.net."`), `as "target.example.net"`},
		{"long-form IPv6", body("AAAA", "www", `data = "2001:0db8:0000:0000:0000:0000:0000:0001"`), `as "2001:db8::1"`},
		{"missing field", body("MX", "@", `data = "mx1.example.net"`), `priority is required for MX records`},
		{"field the type does not use", body("A", "www", "data = \"192.0.2.1\"\n    priority = 10"), `priority is not used by A records`},
		{"CAA without flags", body("CAA", "@", "data = \"letsencrypt.org\"\n    tag = \"issue\""), `flags is required for CAA records`},
		{"NS", body("NS", "sub", `data = "ns1.example.net"`), `NS records are not managed`},
		{"SRV name with service and protocol", body("SRV", "_sip._tcp", "data = \"sip.example.net\"\n    priority = 1\n    weight = 0\n    port = 5060\n    service = \"_sip\"\n    protocol = \"_tcp\""), `their own fields`},
		{"no record block", "resource \"godaddy_dns_record\" \"x\" {\n  domain = \"example.org\"\n  type   = \"A\"\n  name   = \"www\"\n}", `at least one record block`},
		{"ttl below the minimum", strings.Replace(wwwConfig, "ttl    = 600", "ttl    = 300", 1), `minimum is 600`},
		{"empty customer", strings.Replace(wwwConfig, "ttl    = 600", "customer = \"\"", 1), `customer is empty`},

		// data comes from a resource that does not exist yet, so it is
		// unknown at plan time. The other mistakes must still be reported.
		{"unknown data, unsupported type", unknownData + body("NS", "sub", `data = terraform_data.later.output`), `NS records are not managed`},
		{"unknown data, missing field", unknownData + body("MX", "@", `data = terraform_data.later.output`), `priority is required for MX records`},
		{"unknown data, bad name", unknownData + body("A", "WWW", `data = terraform_data.later.output`), `as "www"`},
	}
	var steps []resource.TestStep
	for _, tc := range cases {
		steps = append(steps, resource.TestStep{
			Config:      config(f.URL, tc.body),
			PlanOnly:    true,
			ExpectError: phrase(tc.want),
		})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV5ProviderFactories: testProviders(), Steps: steps})

	if requests := f.log(); len(requests) != 0 {
		t.Errorf("validation sent requests: %v", requests)
	}
}

// A read that fails keeps the resource in state. Only an empty answer means
// the group is gone.
func TestDNSRecord_readErrorsKeepTheResource(t *testing.T) {
	f := newFakeGoDaddy(t, "A/www")
	const path = "GET /v1/domains/example.org/records/A/www"
	failing := func(reply fakeReply, want string) resource.TestStep {
		return resource.TestStep{
			PreConfig:   func() { f.reply(path, reply) },
			Config:      config(f.URL, wwwConfig),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(want),
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{Config: config(f.URL, wwwConfig)},
			// Terraform wraps long messages, so each pattern is one word.
			failing(fakeReply{status: 404, body: problemJSON("UNKNOWN_DOMAIN", "no zone")}, `UNKNOWN_DOMAIN`),
			failing(fakeReply{status: 403, body: problemJSON("ACCESS_DENIED", "no")}, `ACCESS_DENIED`),
			failing(fakeReply{status: 401}, `domains\.domain:read`),
			{
				// The resource is still in state, and nothing has changed.
				Config:   config(f.URL, wwwConfig),
				PlanOnly: true,
				Check:    resource.TestCheckResourceAttr("godaddy_dns_record.www", "id", "example.org/A/www"),
			},
		},
	})
	f.check(t)
}

// With a base URL that is not HTTPS and not this machine, the resource
// refuses before it sends anything.
func TestDNSRecord_refusesAnUnencryptedBaseURL(t *testing.T) {
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config:      config("http://godaddy.invalid", wwwConfig),
				ExpectError: phrase(`Refusing to use this baseurl`),
			},
		},
	})
}

// When the domain's nameservers are not GoDaddy's the resource still works,
// and reads the domain once per Terraform command, not once per resource.
func TestDNSRecord_domainIsReadOncePerRun(t *testing.T) {
	f := newFakeGoDaddy(t, "A/www", "A/api", "A/app")
	f.nameservers = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
	var body strings.Builder
	for _, name := range []string{"www", "api", "app"} {
		body.WriteString(strings.NewReplacer(`"www"`, fmt.Sprintf("%q", name)).Replace(wwwConfig))
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: testProviders(),
		Steps: []resource.TestStep{
			{
				Config: config(f.URL, body.String()),
				Check: func(*terraform.State) error {
					// The plan before a first create reads nothing, so the
					// apply is the only command that has run the resource.
					// It created three resources and must have read the
					// domain once, not three times.
					writes := 0
					for _, name := range []string{"www", "api", "app"} {
						writes += f.count("PUT /v1/domains/example.org/records/A/" + name)
					}
					if writes != 3 {
						return fmt.Errorf("%d writes, want 3", writes)
					}
					if reads := f.count("GET /v1/domains/example.org"); reads != 1 {
						return fmt.Errorf("the domain was read %d times while creating three resources, want 1", reads)
					}
					return nil
				},
			},
		},
	})
	f.check(t)
}

// Import refuses an ID it cannot use, before it sends anything.
func TestDNSRecord_importRejectsBadIDs(t *testing.T) {
	f := newFakeGoDaddy(t)
	cases := map[string]string{
		"example.org/MX":       "must be domain/type/name",
		"a/b/example.org/MX/@": "must be domain/type/name",
		"/example.org/MX/@":    "customer is empty",
		"Example.org/MX/@":     `as "example.org"`,
		"example.org/NS/@":     "NS records are not managed",
		"example.org/MX/MAIL":  `as "mail"`,
	}
	var steps []resource.TestStep
	for id, want := range cases {
		steps = append(steps, resource.TestStep{
			Config:        config(f.URL, mxConfig),
			ResourceName:  "godaddy_dns_record.mx",
			ImportState:   true,
			ImportStateId: id,
			ExpectError:   phrase(want),
		})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV5ProviderFactories: testProviders(), Steps: steps})

	if requests := f.log(); len(requests) != 0 {
		t.Errorf("a rejected import sent requests: %v", requests)
	}
}

// Adding customer to a resource that has none replaces it, and the plan
// warns. Terraform's test framework does not show warnings, so the decision
// is tested here.
func TestCustomerAdded(t *testing.T) {
	model := func(name string, customer types.String) dnsRecordModel {
		return dnsRecordModel{
			Domain: types.StringValue("example.org"), Type: types.StringValue("MX"),
			Name: types.StringValue(name), Customer: customer,
		}
	}
	none, set := types.StringNull(), types.StringValue("1234")
	cases := []struct {
		name        string
		state, plan dnsRecordModel
		want        bool
	}{
		{"customer added to the same group", model("@", none), model("@", set), true},
		{"customer unchanged", model("@", set), model("@", set), false},
		{"no customer at all", model("@", none), model("@", none), false},
		{"customer removed", model("@", set), model("@", none), false},
		{"another group", model("@", none), model("mail", set), false},
		{"customer not known yet", model("@", none), model("@", types.StringUnknown()), false},
	}
	for _, tc := range cases {
		if got := customerAdded(tc.state, tc.plan); got != tc.want {
			t.Errorf("%s: customerAdded = %v, want %v", tc.name, got, tc.want)
		}
	}
}
```

- [ ] **Step 4: Add the mux check**

In `main_test.go`, in `TestMuxServesBothProviders`, immediately after

```go
	if _, ok := resp.ResourceSchemas["godaddy_domain_record"]; !ok {
		t.Error("godaddy_domain_record is not served; the SDKv2 half is missing")
	}
```

add

```go
	if _, ok := resp.ResourceSchemas["godaddy_dns_record"]; !ok {
		t.Error("godaddy_dns_record is not served; the framework half is missing")
	}
```

Then create `mux_resources_test.go` at the repository root. The spec asks for this test under "Mux": with the token given only in the environment, an old resource and a new resource must send the same credential to the same base URL. Plan 2 could not write it, because there was no new resource. It imports one resource from each half, which only reads, and it leaves the one-second throttle in place, so it takes about five seconds.

```go
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The two halves of the provider are configured from one provider block.
// This runs a real Terraform import of one resource from each half, with the
// token given only in the environment, and checks that both halves sent the
// same credential to the same server.
//
// It takes several seconds: both halves share the one-request-per-second
// throttle, which this test leaves in place.
func TestMuxBothHalvesUseTheSameCredentialsAndBaseURL(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("GODADDY_API_TOKEN", "env-token")

	var mu sync.Mutex
	seen := map[string][]string{} // which half sent a request, to the Authorization values sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only the old resource reads the whole-zone list, and only the new
		// one reads a group at /records/{type}/{name}. Either may read the
		// domain itself.
		half := "either"
		switch {
		case strings.HasSuffix(r.URL.Path, "/records"):
			half = "old"
		case strings.Contains(r.URL.Path, "/records/"):
			half = "new"
		}
		mu.Lock()
		seen[half] = append(seen[half], r.Header.Get("Authorization"))
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/domains/example.org":
			_, _ = fmt.Fprint(w, `{"domain":"example.org","domainId":1,"nameServers":["ns01.domaincontrol.com","ns02.domaincontrol.com"]}`)
		case r.URL.Path == "/v1/domains/example.org/records" && r.URL.Query().Get("offset") == "1":
			_, _ = fmt.Fprint(w, `[{"type":"A","name":"@","data":"192.0.2.1","ttl":3600}]`)
		case r.URL.Path == "/v1/domains/example.org/records/A/www":
			_, _ = fmt.Fprint(w, `[{"type":"A","name":"www","data":"192.0.2.2","ttl":3600}]`)
		default:
			_, _ = fmt.Fprint(w, `[]`)
		}
	}))
	defer srv.Close()

	// No token here: it comes from the environment.
	config := fmt.Sprintf(`
provider "godaddy" {
  baseurl = %q
}

resource "godaddy_domain_record" "old" {
  domain    = "example.org"
  addresses = ["192.0.2.1"]
}

resource "godaddy_dns_record" "new" {
  domain = "example.org"
  type   = "A"
  name   = "www"

  record {
    data = "192.0.2.2"
  }
}
`, srv.URL)

	resource.UnitTest(t, resource.TestCase{
		ProtoV5ProviderFactories: map[string]func() (tfprotov5.ProviderServer, error){
			"godaddy": func() (tfprotov5.ProviderServer, error) {
				server, err := muxServer(context.Background())
				if err != nil {
					return nil, err
				}
				return server(), nil
			},
		},
		Steps: []resource.TestStep{
			// Import only reads, and without ImportStatePersist nothing is
			// kept in state, so nothing is written or destroyed.
			{Config: config, ResourceName: "godaddy_domain_record.old", ImportState: true, ImportStateId: "example.org"},
			{Config: config, ResourceName: "godaddy_dns_record.new", ImportState: true, ImportStateId: "example.org/A/www"},
		},
	})

	mu.Lock()
	defer mu.Unlock()
	for _, half := range []string{"old", "new", "either"} {
		if len(seen[half]) == 0 && half != "either" {
			t.Errorf("the %s half sent no request to the server in baseurl", half)
		}
		for _, authorization := range seen[half] {
			if authorization != "Bearer env-token" {
				t.Errorf("the %s half sent Authorization %q, want the token from the environment", half, authorization)
			}
		}
	}
}
```

- [ ] **Step 5: Run them to see them fail**

First run `go mod tidy`. The `go get` in Step 2 records the testing module but not the modules it needs in turn, and without them the test packages do not load (`missing go.sum entry`). The test files now import the module, so tidy keeps it.

Run: `go mod tidy && go test ./internal/provider -run 'TestDNSRecord_|TestCustomerAdded' -count=1; go test . -run 'TestMux(ServesBothProviders|BothHalves)' -count=1`
Expected: the first is a build failure containing `unknown field newClient in struct literal of type godaddyProvider`. The second fails: `TestMuxServesBothProviders` with `godaddy_dns_record is not served; the framework half is missing`, and `TestMuxBothHalvesUseTheSameCredentialsAndBaseURL` because no provider serves `godaddy_dns_record` yet.

- [ ] **Step 6: Write the resource**

Create `internal/provider/dns_record_resource.go`:

```go
package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// defaultTTL is the TTL of a group whose configuration does not set one.
const defaultTTL = 3600

var (
	_ resource.Resource                   = (*dnsRecordResource)(nil)
	_ resource.ResourceWithConfigure      = (*dnsRecordResource)(nil)
	_ resource.ResourceWithValidateConfig = (*dnsRecordResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*dnsRecordResource)(nil)
	_ resource.ResourceWithImportState    = (*dnsRecordResource)(nil)
)

// dnsRecordResource is godaddy_dns_record. It is the Terraform side only:
// it converts between Terraform's values and a group, and reports results.
// What it does at GoDaddy is in dns_record_ops.go.
type dnsRecordResource struct {
	data *providerData
}

// NewDNSRecordResource returns the godaddy_dns_record resource.
func NewDNSRecordResource() resource.Resource {
	return &dnsRecordResource{}
}

type dnsRecordModel struct {
	ID       types.String `tfsdk:"id"`
	Domain   types.String `tfsdk:"domain"`
	Type     types.String `tfsdk:"type"`
	Name     types.String `tfsdk:"name"`
	TTL      types.Int64  `tfsdk:"ttl"`
	Customer types.String `tfsdk:"customer"`
	Records  types.Set    `tfsdk:"record"`
}

type recordModel struct {
	Data     types.String `tfsdk:"data"`
	Priority types.Int64  `tfsdk:"priority"`
	Weight   types.Int64  `tfsdk:"weight"`
	Port     types.Int64  `tfsdk:"port"`
	Service  types.String `tfsdk:"service"`
	Protocol types.String `tfsdk:"protocol"`
	Flags    types.Int64  `tfsdk:"flags"`
	Tag      types.String `tfsdk:"tag"`
}

var recordObjectType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"data":     types.StringType,
	"priority": types.Int64Type,
	"weight":   types.Int64Type,
	"port":     types.Int64Type,
	"service":  types.StringType,
	"protocol": types.StringType,
	"flags":    types.Int64Type,
	"tag":      types.StringType,
}}

func (r *dnsRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_record"
}

func (r *dnsRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages every DNS record of one type at one name in a GoDaddy domain, for example all MX records at `@`. " +
			"It reads and writes only that type and name. Records it does not declare are never changed. " +
			"If records of this type already exist at this name, create fails and tells you how to import them.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`domain/type/name`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The record type, in upper case: `A`, `AAAA`, `CAA`, `CNAME`, `MX`, `SRV` or `TXT`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The record name relative to the domain, in lower case with no trailing dot. `@` is the domain itself. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"ttl": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(defaultTTL),
				MarkdownDescription: "Time to live in seconds, shared by every record in the group. At least 600. Defaults to 3600.",
			},
			"customer": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
		},
		Blocks: map[string]schema.Block{
			"record": schema.SetNestedBlock{
				MarkdownDescription: "One record. At least one is required.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"data": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The value: an address for `A` and `AAAA`, a hostname for `CNAME`, `MX` and `SRV`, the text for `TXT`, the value alone for `CAA`.",
						},
						"priority": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `MX` and `SRV`. Not allowed on other types.",
						},
						"weight": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`. Not allowed on other types.",
						},
						"port": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`. Not allowed on other types.",
						},
						"service": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`, such as `_sip`. Not allowed on other types.",
						},
						"protocol": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`, such as `_tcp`. Not allowed on other types.",
						},
						"flags": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `CAA`, 0 to 255. Not allowed on other types.",
						},
						"tag": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `CAA`, such as `issue` or `issuewild`. Not allowed on other types.",
						},
					},
				},
			},
		},
	}
}

func (r *dnsRecordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("godaddy_dns_record was given %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.data = data
}

// ready reports whether the resource may send requests. It is the first
// thing every operation checks, before any request.
func (r *dnsRecordResource) ready(diags *diag.Diagnostics) bool {
	if r.data == nil || r.data.client == nil {
		diags.AddError("The GoDaddy provider is not configured",
			"godaddy_dns_record has no API client. Check the provider's token and baseurl.")
		return false
	}
	if detail := baseURLProblem(r.data.baseURL); detail != "" {
		diags.AddError("Refusing to use this baseurl", detail)
		return false
	}
	return true
}

// toGroup converts Terraform's values to a group. A value that is not known
// yet is left at its zero value and named in the second result. That happens
// while a configuration that refers to another resource is being validated
// or planned; at apply everything is known.
func toGroup(ctx context.Context, m dnsRecordModel) (group, unknowns, diag.Diagnostics) {
	u := unknowns{
		domain:  m.Domain.IsUnknown(),
		kind:    m.Type.IsUnknown(),
		name:    m.Name.IsUnknown(),
		ttl:     m.TTL.IsUnknown(),
		records: m.Records.IsUnknown(),
	}
	g := group{
		Customer: m.Customer.ValueString(),
		Domain:   m.Domain.ValueString(),
		Type:     m.Type.ValueString(),
		Name:     m.Name.ValueString(),
		TTL:      defaultTTL,
	}
	if !m.TTL.IsNull() && !m.TTL.IsUnknown() {
		g.TTL = m.TTL.ValueInt64()
	}

	var models []recordModel
	if !m.Records.IsNull() && !m.Records.IsUnknown() {
		if diags := m.Records.ElementsAs(ctx, &models, false); diags.HasError() {
			return group{}, u, diags
		}
	}
	number := func(v types.Int64) *int64 {
		if v.IsUnknown() {
			return nil
		}
		return v.ValueInt64Pointer()
	}
	text := func(v types.String) *string {
		if v.IsUnknown() {
			return nil
		}
		return v.ValueStringPointer()
	}
	for _, rm := range models {
		g.Records = append(g.Records, record{
			Data:     rm.Data.ValueString(),
			Priority: number(rm.Priority),
			Weight:   number(rm.Weight),
			Port:     number(rm.Port),
			Service:  text(rm.Service),
			Protocol: text(rm.Protocol),
			Flags:    number(rm.Flags),
			Tag:      text(rm.Tag),
		})
		unknown := map[string]bool{}
		for name, isUnknown := range map[string]bool{
			"data": rm.Data.IsUnknown(), "priority": rm.Priority.IsUnknown(), "weight": rm.Weight.IsUnknown(),
			"port": rm.Port.IsUnknown(), "service": rm.Service.IsUnknown(), "protocol": rm.Protocol.IsUnknown(),
			"flags": rm.Flags.IsUnknown(), "tag": rm.Tag.IsUnknown(),
		} {
			if isUnknown {
				unknown[name] = true
			}
		}
		u.fields = append(u.fields, unknown)
	}
	return g, u, nil
}

// problemsIn checks a configuration or a plan: every known value of the
// group, and customer when it is set.
func problemsIn(ctx context.Context, m dnsRecordModel) (group, unknowns, []problem, diag.Diagnostics) {
	g, u, diags := toGroup(ctx, m)
	if diags.HasError() {
		return g, u, nil, diags
	}
	problems := validateKnown(g, u)
	if !m.Customer.IsNull() && !m.Customer.IsUnknown() {
		if detail := customerProblem(m.Customer.ValueString()); detail != "" {
			problems = append(problems, problem{"customer", "Invalid customer", detail})
		}
	}
	return g, u, problems, nil
}

// customerAdded reports whether plan sets customer on the group that state
// holds without one. Terraform replaces the resource for that, which deletes
// the records and creates them again.
func customerAdded(state, plan dnsRecordModel) bool {
	sameGroup := state.Domain.Equal(plan.Domain) && state.Type.Equal(plan.Type) && state.Name.Equal(plan.Name)
	return sameGroup && state.Customer.IsNull() && !plan.Customer.IsNull() && !plan.Customer.IsUnknown()
}

// recordSet converts records to the value of the record block.
func recordSet(ctx context.Context, records []record) (types.Set, diag.Diagnostics) {
	models := make([]recordModel, len(records))
	for i, r := range records {
		models[i] = recordModel{
			Data:     types.StringValue(r.Data),
			Priority: types.Int64PointerValue(r.Priority),
			Weight:   types.Int64PointerValue(r.Weight),
			Port:     types.Int64PointerValue(r.Port),
			Service:  types.StringPointerValue(r.Service),
			Protocol: types.StringPointerValue(r.Protocol),
			Flags:    types.Int64PointerValue(r.Flags),
			Tag:      types.StringPointerValue(r.Tag),
		}
	}
	return types.SetValueFrom(ctx, recordObjectType, models)
}

func addProblems(diags *diag.Diagnostics, problems []problem) {
	for _, p := range problems {
		diags.AddAttributeError(path.Root(p.Attr), p.Summary, p.Detail)
	}
}

func addNotices(diags *diag.Diagnostics, notices []notice) {
	for _, n := range notices {
		diags.AddWarning(n.Summary, n.Detail)
	}
}

// warnIfServedElsewhere warns when the domain's nameservers are not
// GoDaddy's. GoDaddy then still stores and returns the zone's records, but
// no resolver sees them. It is a warning, not an error: refusing would also
// block destroy, import, and preparing records before a domain moves in.
func (r *dnsRecordResource) warnIfServedElsewhere(ctx context.Context, g group, diags *diag.Diagnostics) {
	if r.data.nameservers.servedElsewhere(ctx, r.data.client, g.Customer, g.Domain) {
		diags.AddWarning("These records are not being served",
			fmt.Sprintf("The nameservers of %s are not GoDaddy's, so these records are not being served. GoDaddy still stores them, and this resource still manages them there.", g.Domain))
	}
}

// ValidateConfig runs at validate and plan time. Nothing in it needs GoDaddy.
func (r *dnsRecordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config dnsRecordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A value that is not known yet is skipped here and checked in Create
	// and Update, when everything is known.
	_, _, problems, diags := problemsIn(ctx, config)
	resp.Diagnostics.Append(diags...)
	addProblems(&resp.Diagnostics, problems)
}

// ModifyPlan warns about the one replace that is easy to cause by accident.
func (r *dnsRecordResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var state, plan dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if customerAdded(state, plan) {
		resp.Diagnostics.AddAttributeWarning(path.Root("customer"), "Setting customer replaces this record group",
			fmt.Sprintf("This resource was created or imported without customer. Setting it now makes Terraform delete the %s records at %q and create them again. To avoid that, remove the resource from state and import it with the ID %s/%s.",
				plan.Type.ValueString(), plan.Name.ValueString(), plan.Customer.ValueString(), state.ID.ValueString()))
	}
}

func (r *dnsRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g, u, problems, diags := problemsIn(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if u.any() {
		resp.Diagnostics.AddError("Unknown value at apply", "A value of this godaddy_dns_record is still unknown. This is a bug in the provider.")
	}
	addProblems(&resp.Diagnostics, problems)
	if resp.Diagnostics.HasError() {
		return
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := createGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not create the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)

	plan.ID = types.StringValue(g.id())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *dnsRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	identity := group{
		Customer: state.Customer.ValueString(),
		Domain:   state.Domain.ValueString(),
		Type:     state.Type.ValueString(),
		Name:     state.Name.ValueString(),
	}

	r.warnIfServedElsewhere(ctx, identity, &resp.Diagnostics)
	got, gone, notices, err := readGroup(ctx, r.data.client, identity)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the DNS record group", err.Error())
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	addNotices(&resp.Diagnostics, notices)

	records, diags := recordSet(ctx, got.Records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.ID = types.StringValue(identity.id())
	state.TTL = types.Int64Value(got.TTL)
	state.Records = records
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *dnsRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g, u, problems, diags := problemsIn(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if u.any() {
		resp.Diagnostics.AddError("Unknown value at apply", "A value of this godaddy_dns_record is still unknown. This is a bug in the provider.")
	}
	addProblems(&resp.Diagnostics, problems)
	if resp.Diagnostics.HasError() {
		return
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := updateGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not update the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)

	plan.ID = types.StringValue(g.id())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *dnsRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g := group{
		Customer: state.Customer.ValueString(),
		Domain:   state.Domain.ValueString(),
		Type:     state.Type.ValueString(),
		Name:     state.Name.ValueString(),
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := deleteGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not delete the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)
}

// ImportState accepts domain/type/name, or customer/domain/type/name for a
// reseller. It only fills in which group to manage; Read then fetches it.
func (r *dnsRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	parts := strings.Split(req.ID, "/")
	var customer types.String
	switch len(parts) {
	case 3:
		customer = types.StringNull()
	case 4:
		customer = types.StringValue(parts[0])
		parts = parts[1:]
	default:
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("The import ID is %q. It must be domain/type/name, such as example.org/MX/@, or customer/domain/type/name for a reseller.", req.ID))
		return
	}
	if !customer.IsNull() {
		if detail := customerProblem(customer.ValueString()); detail != "" {
			resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("The import ID is %q. %s", req.ID, detail))
			return
		}
	}
	domain, recordType, name := parts[0], parts[1], parts[2]
	if problems := validateIdentity(domain, recordType, name); len(problems) > 0 {
		for _, p := range problems {
			resp.Diagnostics.AddError("Invalid import ID: "+p.Summary, p.Detail)
		}
		return
	}

	identity := group{Domain: domain, Type: recordType, Name: name}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), identity.id())...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("domain"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("type"), recordType)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("customer"), customer)...)
}
```

- [ ] **Step 7: Wire it into the provider**

Four edits to `internal/provider/provider.go`.

Replace

```go
type godaddyProvider struct {
	version string
}
```

with

```go
type godaddyProvider struct {
	version string

	// newClient builds the API client. It is api.NewClient unless a test
	// has replaced it.
	newClient func(baseURL string, creds api.Credentials) (*api.Client, error)
}
```

Replace

```go
		return &godaddyProvider{version: version}
```

with

```go
		return &godaddyProvider{version: version, newClient: api.NewClient}
```

In the comment above `Configure`, replace `so (see ClientFrom).` with `so (see dnsRecordResource.ready).`, and in `Configure` replace

```go
	client, err := api.NewClient(settings.BaseURL, settings.Credentials)
	if err != nil {
		return
	}
	resp.ResourceData = client
	resp.DataSourceData = client
```

with

```go
	client, err := p.newClient(settings.BaseURL, settings.Credentials)
	if err != nil {
		return
	}
	data := &providerData{
		client:      client,
		baseURL:     settings.BaseURL,
		nameservers: &nameserverCache{},
	}
	resp.ResourceData = data
	resp.DataSourceData = data
```

Replace

```go
func (p *godaddyProvider) Resources(_ context.Context) []func() resource.Resource {
	return nil
}
```

with

```go
func (p *godaddyProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewDNSRecordResource,
	}
}
```

- [ ] **Step 8: Tidy the module**

Run: `go mod tidy && grep -n terraform-plugin-testing go.mod`
Expected: one line, `github.com/hashicorp/terraform-plugin-testing v1.16.0`, in a `require` block without `// indirect`.

- [ ] **Step 9: Run the tests to see them pass**

Run: `go build ./... && go vet ./... && go test -race -count=1 ./...`
Expected, in about 25 seconds:

```
ok  	github.com/n3integration/terraform-provider-godaddy	...
ok  	github.com/n3integration/terraform-provider-godaddy/api	...
ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider	...
ok  	github.com/n3integration/terraform-provider-godaddy/plugin/godaddy	...
```

Terraform wraps long error messages. The `phrase` helper in the test file builds patterns that allow a line break between words; use it for any new multi-word `ExpectError`.

- [ ] **Step 9a: Prove the read-once test can fail**

In `servedElsewhere` in `safety.go`, temporarily add one line so that nothing is ever found in the cache:

```go
	entry, ok := c.entries[key]
	ok = false
	if !ok {
```

Run: `go test ./internal/provider -run 'TestDNSRecord_domainIsReadOncePerRun|TestNameserverCache' -count=1`
Expected: `FAIL`, with `the domain was read 3 times while creating three resources, want 1` from the first test and `the domain was read 3 times, want 1` from the second.

Remove the line. Run the same command again.
Expected: `ok`. Confirm it is gone: `grep -c 'ok = false' internal/provider/safety.go` prints `0`.

- [ ] **Step 10: Run the resource tests on OpenTofu, if it is installed**

Run: `which tofu && TF_ACC_TERRAFORM_PATH=$(which tofu) TF_ACC_PROVIDER_NAMESPACE=hashicorp TF_ACC_PROVIDER_HOST=registry.opentofu.org go test ./internal/provider -run 'TestDNSRecord_' -count=1`
Expected: `ok`. If `tofu` is not installed, skip this step and say so in the report; the matrix that makes it mandatory belongs to step 7.

- [ ] **Step 11: Give CI a Terraform binary**

In `.github/workflows/ci.yml`, in the `test` job, insert this step between `Set up Go` and `Check go.mod is tidy`:

```yaml
      # The resource tests in internal/provider drive a real Terraform binary
      # against a fake GoDaddy on localhost. The wrapper script must be off:
      # it changes the binary's output and breaks the test framework.
      - name: Set up Terraform
        uses: hashicorp/setup-terraform@dfe3c3f87815947d99a8997f908cb6525fc44e9e # v4.0.1
        with:
          terraform_version: '1.16.0'
          terraform_wrapper: false
```

Run: `ruby -ryaml -e 'puts YAML.load_file(".github/workflows/ci.yml")["jobs"]["test"]["steps"].map{|s| s["name"]}.inspect'`
Expected: `["Checkout", "Set up Go", "Set up Terraform", "Check go.mod is tidy", "Build", "Vet", "Test"]`

- [ ] **Step 12: Lint and commit**

Run: `make lint`
Expected: `0 issues.`

```bash
git add internal/provider/dns_record_resource.go internal/provider/dns_record_resource_test.go internal/provider/provider.go main_test.go mux_resources_test.go go.mod go.sum .github/workflows/ci.yml
git commit -m "feat: add the godaddy_dns_record resource"
```

---

### Task 8: One live test

A single test against GoDaddy itself, off by default. It runs only when `TF_ACC` is exactly `1`, `GODADDY_API_TOKEN` holds a token, and `GODADDY_ACC_DOMAIN` names a domain that nothing depends on; with any of the three missing it skips. There is no default domain. It manages one TXT group under a random `_tfacc-` name and fails if any record at any other name differs afterwards.

It reads the whole zone with `GetDomainRecords`, the old resource's read call. That call only reads. It also logs every response, so **the output of a live run contains the zone's records. Do not paste that output into the repository, a pull request or a public issue.**

**Files:**
- Test: `internal/provider/dns_record_acc_test.go`
- Modify: `go.sum`

- [ ] **Step 1: Write the test**

Create `internal/provider/dns_record_acc_test.go`:

```go
package provider

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/n3integration/terraform-provider-godaddy/api"
)

// accPrefix starts the name of every record the live test creates.
const accPrefix = "_tfacc-"

// zoneExcept lists every record in the zone that is not at name, as sorted
// lines. The test owns the records at one name; nothing else may change.
//
// GetDomainRecords logs each response, so the output of a live run contains
// the zone's records.
func zoneExcept(t *testing.T, client *api.Client, domain, name string) []string {
	t.Helper()
	records, err := client.GetDomainRecords("", domain)
	if err != nil {
		t.Fatalf("reading the zone: %s", err)
	}
	var lines []string
	for _, r := range records {
		if r.Name == name {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s %q ttl=%d priority=%d", r.Type, r.Name, r.Data, r.TTL, r.Priority))
	}
	sort.Strings(lines)
	return lines
}

// TestAccDNSRecord_live runs against GoDaddy itself. It runs only when
// TF_ACC is exactly "1", GODADDY_API_TOKEN holds a token, and
// GODADDY_ACC_DOMAIN names a domain that nothing depends on. There is no
// default domain. It creates, changes, imports and destroys one TXT group
// under a random _tfacc- name, and fails if any other record in the zone is
// different afterwards.
func TestAccDNSRecord_live(t *testing.T) {
	domain, token := os.Getenv("GODADDY_ACC_DOMAIN"), os.Getenv("GODADDY_API_TOKEN")
	if os.Getenv("TF_ACC") != "1" || domain == "" || token == "" {
		t.Skip("set TF_ACC=1, GODADDY_API_TOKEN and GODADDY_ACC_DOMAIN to run the live test")
	}
	client, err := api.NewClient(DefaultBaseURL, api.Credentials{Token: token})
	if err != nil {
		t.Fatal(err)
	}

	name := accPrefix + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	const address = "godaddy_dns_record.acc"
	body := func(ttl int, values ...string) string {
		var records strings.Builder
		for _, v := range values {
			fmt.Fprintf(&records, "\n  record {\n    data = %q\n  }", v)
		}
		return fmt.Sprintf("resource \"godaddy_dns_record\" \"acc\" {\n  domain = %q\n  type   = \"TXT\"\n  name   = %q\n  ttl    = %d\n%s\n}\n",
			domain, name, ttl, records.String())
	}

	before := zoneExcept(t, client, domain, name)

	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: map[string]func() (tfprotov5.ProviderServer, error){
			"godaddy": providerserver.NewProtocol5WithError(New("acc")()),
		},
		Steps: []resource.TestStep{
			{
				Config: body(600, "terraform acceptance test"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", domain+"/TXT/"+name),
					resource.TestCheckResourceAttr(address, "record.#", "1"),
				),
			},
			{
				Config: body(3600, "terraform acceptance test", "second value"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "ttl", "3600"),
					resource.TestCheckResourceAttr(address, "record.#", "2"),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     domain + "/TXT/" + name,
				ImportStateVerify: true,
			},
		},
	})

	after := zoneExcept(t, client, domain, name)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("records other than those at %s changed\nbefore: %v\nafter:  %v", name, before, after)
	}
	if left, err := client.GetRecordGroup(t.Context(), "", domain, "TXT", name); err != nil || len(left) != 0 {
		t.Errorf("the test group was not destroyed: %+v, err = %v", left, err)
	}
}
```

- [ ] **Step 2: Verify it compiles and skips**

First run `go mod tidy`. This test is the first file to import the testing module's `acctest` package, which needs a module (`golang.org/x/term`) that `go.sum` does not list yet. Expect two lines added to `go.sum`.

Run: `go vet ./internal/provider && go test ./internal/provider -run TestAcc -count=1 -v 2>&1 | tail -4`
Expected:

```
    dns_record_acc_test.go:52: set TF_ACC=1, GODADDY_API_TOKEN and GODADDY_ACC_DOMAIN to run the live test
--- SKIP: TestAccDNSRecord_live (0.00s)
PASS
ok  	github.com/n3integration/terraform-provider-godaddy/internal/provider	...
```

Then check the guard: `TF_ACC=0 GODADDY_API_TOKEN=x GODADDY_ACC_DOMAIN=x go test ./internal/provider -run TestAcc -count=1 -v 2>&1 | grep -c SKIP`
Expected: `1`. `TF_ACC=0` must not run a test that writes to a real zone.

- [ ] **Step 3: Commit**

```bash
git add internal/provider/dns_record_acc_test.go go.sum
git commit -m "test: add a live acceptance test for godaddy_dns_record"
```

- [ ] **Step 4: Ask for the live run**

Do not run the live test yourself unless the user has given you a token and a domain for it in this session. It writes to a real DNS zone. Report that the test is ready and give the user this command:

```bash
TF_ACC=1 GODADDY_API_TOKEN=... GODADDY_ACC_DOMAIN=... go test ./internal/provider -run TestAccDNSRecord_live -count=1 -v
```

It takes about a minute, because the real client sends one request a second. Expected: `--- PASS: TestAccDNSRecord_live`. Record the result, or that it was not run, in the final report. The work is not ready to release until this has passed once.

---

### Task 9: Documentation

Four places say which resource to use and why. The explanation is the same in each: the two resources call different GoDaddy endpoints, and the difference is shown as requests, side by side. Keep the wording plain. State what each resource does; do not call either one names.

Every statement about `godaddy_domain_record` below comes from the spec's Appendix A (findings F1, F2, F3, F9, F10) and the probe results in `docs/godaddy-api-behaviour.md`. Do not strengthen them.

**Files:**
- Create: `docs/resources/dns_record.md`
- Modify: `README.md`
- Modify: `docs/index.md`
- Modify: `docs/resources/domain_record.md`
- Modify: `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md`

- [ ] **Step 1: Write the resource page**

Create `docs/resources/dns_record.md`. The Schema section at the end is written by hand in the format `tfplugindocs` produces; its descriptions are the `MarkdownDescription` strings in `dns_record_resource.go` and must stay identical to them.

````markdown
---
page_title: "godaddy_dns_record Resource - terraform-provider-godaddy"
subcategory: "infrastructure"
description: |-
  Manages every DNS record of one type at one name in a GoDaddy domain.
---

# godaddy_dns_record (Resource)

Manages every DNS record of one type at one name in a GoDaddy domain: for example, all MX records
at `@`, or the A records at `www`. It reads and writes that type and name only. Records it does
not declare are never changed.

## Example Usage

```terraform
resource "godaddy_dns_record" "www" {
  domain = "example.org"
  type   = "A"
  name   = "www"
  ttl    = 600

  record {
    data = "192.0.2.10"
  }
  record {
    data = "192.0.2.11"
  }
}

resource "godaddy_dns_record" "mx" {
  domain = "example.org"
  type   = "MX"
  name   = "@"

  record {
    data     = "mx1.example.net"
    priority = 10
  }
  record {
    data     = "mx2.example.net"
    priority = 20
  }
}

resource "godaddy_dns_record" "caa" {
  domain = "example.org"
  type   = "CAA"
  name   = "@"

  record {
    data  = "letsencrypt.org"
    flags = 0
    tag   = "issue"
  }
}

resource "godaddy_dns_record" "sip" {
  domain = "example.org"
  type   = "SRV"
  name   = "@"

  record {
    data     = "sip.example.net"
    priority = 1
    weight   = 0
    port     = 5060
    service  = "_sip"
    protocol = "_tcp"
  }
}
```

## How it differs from godaddy_domain_record

The two resources call different GoDaddy endpoints. `godaddy_domain_record` writes with the
type-wide endpoint, which replaces every record of a type across the zone. `godaddy_dns_record`
writes with the per-name endpoint, which replaces the records of one type at one name.

| | `godaddy_domain_record` | `godaddy_dns_record` |
|---|---|---|
| Write on apply | `PUT /v1/domains/{domain}/records/{type}`, once for each of A, AAAA, CNAME, MX, SRV and TXT, on every apply | one `PUT /v1/domains/{domain}/records/{type}/{name}` |
| What the write replaces | for each type the configuration has a record of, every record of that type at every name; a type it has none of is sent an empty list, which GoDaddy ignored when measured | the records of that type at that name |
| Before create | nothing is read | the group is read; if it has records, create fails and prints the import command |
| Destroy | every CNAME in the zone is replaced by two defaults (GoDaddy's own `_domainconnect` record was seen to survive) | one `DELETE` on the same path |
| Changing `domain` or `customer` | the same resource is pointed at another zone | the resource is replaced |
| A value GoDaddy will refuse | found during apply, after other types have been written | found at plan time, before any request |

So with `godaddy_domain_record`, a configuration that declares one A record deletes every other A
record in the zone, and the plan does not show it. `godaddy_dns_record` has no code that writes
outside its own type and name. Its tests run against a fake GoDaddy that holds unrelated records,
and fail on any request outside that path.

The behaviour of `godaddy_domain_record` described here was measured against GoDaddy on
2026-11-27. The requests and responses are in
[GoDaddy API behaviour](https://github.com/jeffbeard/terraform-provider-godaddy/blob/main/docs/godaddy-api-behaviour.md).

## Records that already exist

Create fails if GoDaddy already has records of this type at this name. Nothing is overwritten.
Import the group, then change the configuration until the plan shows what you intend.

A new GoDaddy domain comes with default records: an A record at `@`, and CNAME records at `www`
and `_domainconnect`. To manage any of them, import it first.

## Import

The import ID is `domain/type/name`:

```bash
terraform import godaddy_dns_record.mx example.org/MX/@
tofu import godaddy_dns_record.mx example.org/MX/@
```

Resellers who set `customer` put it first, as `customer/domain/type/name`:

```bash
terraform import godaddy_dns_record.mx 1234/example.org/MX/@
```

If you import with the three-part ID and add `customer` to the configuration afterwards, Terraform
plans a replace, which deletes the records and creates them again. The plan shows a warning when
that is the cause.

## Values must be written in canonical form

The provider does not rewrite what you configure. A value in another form is rejected at plan
time, and the error shows the form to use.

- `domain`, `name`, and the `data` of `CNAME`, `MX` and `SRV` records: lower case, no trailing dot.
  `@` means the domain itself, as a name and as `CNAME`, `MX` or `SRV` data.
- `type`: upper case.
- `AAAA` data: the shortest form, in lower case, such as `2001:db8::1`.
- `TXT` and `CAA` data: sent and compared exactly as written.

Each field of a `record` block is either required or not allowed, depending on the type:

| Type | Fields besides `data` |
|---|---|
| `A`, `AAAA`, `CNAME`, `TXT` | none |
| `MX` | `priority` |
| `SRV` | `priority`, `weight`, `port`, `service`, `protocol` |
| `CAA` | `flags`, `tag` |

`NS` and `SOA` are not supported: GoDaddy has no call that deletes them by name.

## SRV

GoDaddy writes and deletes all SRV records at a name together, whatever their service and
protocol. One `godaddy_dns_record` of type `SRV` therefore manages every SRV record at its `name`,
and each `record` block carries its own `service` and `protocol`. Set `name` to the host part, or
to `@`; do not put `_service._protocol` in it.

## Renaming a resource

Renaming a `godaddy_dns_record` block makes Terraform plan a delete of the old address and a
create of the new one, for the same records, in no fixed order. Add a `moved` block so that
nothing is deleted:

```terraform
moved {
  from = godaddy_dns_record.old_name
  to   = godaddy_dns_record.new_name
}
```

## Things to know

- **Plan time.** Each resource is read with its own request, and the provider sends one request a
  second to stay inside GoDaddy's limit. A configuration with 100 of these resources takes about
  100 seconds to plan.
- **Token scopes.** Reading needs `domains.domain:read`. Creating, changing and deleting need
  `domains.dns:update` as well.
- **Nameservers elsewhere.** If the domain's nameservers are not GoDaddy's, GoDaddy still stores
  these records but no resolver sees them. The resource works as usual and adds a warning.
- **TTL.** A group has one TTL, at least 600. If the records at GoDaddy have different TTLs, state
  holds the lowest and a warning lists them.
- **Changes made elsewhere at the same moment.** Create reads the group and then writes it. A
  record added in GoDaddy's console, or by another Terraform run, between those two requests is
  overwritten.
- **`baseurl`.** This resource refuses to run when the provider's `baseurl` is not HTTPS, unless it
  points at this machine.

## Schema

### Required

- `domain` (String) The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.
- `name` (String) The record name relative to the domain, in lower case with no trailing dot. `@` is the domain itself. Changing it replaces the resource.
- `type` (String) The record type, in upper case: `A`, `AAAA`, `CAA`, `CNAME`, `MX`, `SRV` or `TXT`. Changing it replaces the resource.

### Optional

- `customer` (String) Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.
- `record` (Block Set) One record. At least one is required. (see [below for nested schema](#nestedblock--record))
- `ttl` (Number) Time to live in seconds, shared by every record in the group. At least 600. Defaults to 3600.

### Read-Only

- `id` (String) `domain/type/name`.

<a id="nestedblock--record"></a>
### Nested Schema for `record`

Required:

- `data` (String) The value: an address for `A` and `AAAA`, a hostname for `CNAME`, `MX` and `SRV`, the text for `TXT`, the value alone for `CAA`.

Optional:

- `flags` (Number) Required for `CAA`, 0 to 255. Not allowed on other types.
- `port` (Number) Required for `SRV`. Not allowed on other types.
- `priority` (Number) Required for `MX` and `SRV`. Not allowed on other types.
- `protocol` (String) Required for `SRV`, such as `_tcp`. Not allowed on other types.
- `service` (String) Required for `SRV`, such as `_sip`. Not allowed on other types.
- `tag` (String) Required for `CAA`, such as `issue` or `issuewild`. Not allowed on other types.
- `weight` (Number) Required for `SRV`. Not allowed on other types.
````

- [ ] **Step 2: Check the Schema section against the code**

Run:

```bash
for attr in domain name type customer record ttl id data flags port priority protocol service tag weight; do
  grep -q "^- \`$attr\` " docs/resources/dns_record.md || echo "missing from the page: $attr"
done
grep -c 'MarkdownDescription' internal/provider/dns_record_resource.go
```

Expected: no `missing` lines, and `16`: one description for the resource, one for the `record` block, and one for each of the 14 attributes. If the count differs, an attribute was added or removed; bring the page into line.

- [ ] **Step 3: Add the resource to the README**

In `README.md`, insert the following immediately before the line `## Domain Record Resource`:

````markdown
## DNS Record Resource

A `godaddy_dns_record` manages every record of one type at one name: all MX records at `@`, or the
A records at `www`. Use it for new configurations.

```terraform
resource "godaddy_dns_record" "www" {
  domain = "example.org"
  type   = "A"
  name   = "www"
  ttl    = 600

  record {
    data = "192.0.2.10"
  }
}

resource "godaddy_dns_record" "mx" {
  domain = "example.org"
  type   = "MX"
  name   = "@"

  record {
    data     = "mx1.example.net"
    priority = 10
  }
}
```

Supported types are A, AAAA, CAA, CNAME, MX, SRV and TXT. The full reference, including import IDs
and the fields each type needs, is in [docs/resources/dns_record.md](docs/resources/dns_record.md).

### Why it is safer than `godaddy_domain_record`

It calls a narrower GoDaddy endpoint.

| | `godaddy_domain_record` | `godaddy_dns_record` |
|---|---|---|
| Write on apply | `PUT /v1/domains/{domain}/records/{type}`, once for each of A, AAAA, CNAME, MX, SRV and TXT | one `PUT /v1/domains/{domain}/records/{type}/{name}` |
| What the write replaces | for each type the configuration has a record of, every record of that type at every name; a type it has none of is sent an empty list, which GoDaddy ignored when measured | the records of that type at that name |
| Before create | nothing is read | the group is read; if it has records, create fails and prints the import command |
| Destroy | every CNAME in the zone is replaced by two defaults (GoDaddy's own `_domainconnect` record was seen to survive) | one `DELETE` on the same path |

With `godaddy_domain_record`, a configuration that declares one A record deletes every other A
record in the zone, and the plan does not show it. `godaddy_dns_record` has no code that writes
outside its own type and name, and its tests fail on any request that does.

If records of that type already exist at that name, import them instead of creating them:

```bash
terraform import godaddy_dns_record.mx example.org/MX/@
tofu import godaddy_dns_record.mx example.org/MX/@
```
````

Then, immediately after the line `## Domain Record Resource`, insert a blank line and this note, followed by a blank line:

```markdown
> For new configurations use [`godaddy_dns_record`](#dns-record-resource). `godaddy_domain_record`
> replaces every record of each type it configures, across the whole zone, on every apply.
```

The new section uses `example.org`. The old section below it keeps the example names it already has.

Leave the rest of the old section as it is. Reorganising it under a deprecation heading is step 7.

- [ ] **Step 4: Add the resources to the provider index**

In `docs/index.md`, insert the following immediately before the line `## Schema`:

```markdown
## Resources

- [`godaddy_dns_record`](resources/dns_record.md) manages the records of one type at one name. It
  writes with `PUT /v1/domains/{domain}/records/{type}/{name}`, so it can only change the records
  it declares. Use it for new configurations.
- [`godaddy_domain_record`](resources/domain_record.md) manages a whole zone. It writes with
  `PUT /v1/domains/{domain}/records/{type}`, which replaces every record of each type it
  configures, so any other record of those types is deleted on apply.

The two are compared request by request on the
[`godaddy_dns_record`](resources/dns_record.md#how-it-differs-from-godaddy_domain_record) page.
```

- [ ] **Step 5: Point the old resource's page at the new one**

In `docs/resources/domain_record.md`, immediately after the line `# godaddy_domain_record (Resource)`, insert a blank line and:

```markdown
~> For new configurations use [`godaddy_dns_record`](dns_record.md). This resource replaces every
record of each type it configures, across the whole zone, on every apply: a record that is missing
from the configuration is deleted, and the plan does not show it. The two are compared on the
[`godaddy_dns_record`](dns_record.md#how-it-differs-from-godaddy_domain_record) page.
```

`~>` at the start of a paragraph is how the Terraform Registry marks a warning callout.

- [ ] **Step 6: Correct the spec**

The spec still says the provider saves what GoDaddy returned after a write (departure 1). In `docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md` make these three replacements. Each old text occurs once.

Under "Create", replace

```
5. Read the group back and store what GoDaddy returned (see "Reading after a write").
```

with

```
5. Read the group back and compare it with what was written (see "Reading after a write").
```

Under "Reading after a write", replace

```
differs from what was written, the provider saves what GoDaddy returned and adds a warning that
shows both; the next plan shows the difference. If the read-back itself fails, the provider saves
```

with

```
differs from what was written, the provider saves the values it wrote and adds a warning that
shows both; the next plan reads the group again and shows the difference. It cannot save what
GoDaddy returned at this point: Terraform rejects a result that differs from the plan, and on
create marks the resource tainted. If the read-back itself fails, the provider saves
```

Under "Resource tests against a fake server", replace

```
- A read-back that differs from what was written saves what was returned and adds a warning; a
```

with

```
- A read-back that differs from what was written saves what was written and adds a warning; a
```

Then, in "Order of work", change line 5 of the list from

```
5. `godaddy_dns_record`.
```

to

```
5. `godaddy_dns_record`. Done 2026-11-28, with lint from step 3.
```

using the date the work is actually finished.

- [ ] **Step 7: Check the documentation**

Run:

```bash
grep -c 'godaddy_dns_record' README.md docs/index.md docs/resources/domain_record.md docs/resources/dns_record.md
sed -n '/^## DNS Record Resource/,/^## Domain Record Resource/p' README.md | cat - docs/resources/dns_record.md | grep -h -o -E '[a-z0-9_.-]+\.(org|net|com)' | sort -u | tr '\n' ' '; echo
grep -c 'saves what GoDaddy returned\|saves what was returned' docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md
```

Expected: a count above zero for each of the four files; for the second command, which covers the new page and the new README section, exactly `example.org github.com letsencrypt.org mx1.example.net mx2.example.net sip.example.net` (no real domain of ours); `0` for the third.

Read `docs/resources/dns_record.md` and the new README section once through as a user would. The comparison table must render as a table: every row has three cells.

- [ ] **Step 8: Commit**

```bash
git add docs/resources/dns_record.md README.md docs/index.md docs/resources/domain_record.md docs/superpowers/specs/2026-11-26-safe-dns-resources-design.md
git commit -m "docs: document godaddy_dns_record and how it differs from godaddy_domain_record"
```

---

### Task 10: Final verification

- [ ] **Step 1: Everything, from clean**

Run: `go build ./... && go vet ./... && go vet -tags integration ./api && go mod tidy -diff && make lint && go test -race -count=1 ./...`
Expected: no output from build, vet or tidy; `0 issues.`; four `ok` lines.

- [ ] **Step 2: Frozen code is untouched**

Run: `git diff --stat main -- plugin/godaddy api/client.go api/domains.go api/types.go | wc -l`
Expected: `0`.

- [ ] **Step 3: The release build still works**

Run: `goreleaser release --snapshot --clean 2>&1 | tail -3` if `goreleaser` is installed.
Expected: `release succeeded`. If it is not installed, say so in the report; CI's `release-config` job runs the same thing.

- [ ] **Step 4: Report**

Report: the commits (`git log --oneline main..HEAD`), the output of Steps 1 to 3, whether Task 7 Step 10 (OpenTofu) ran, whether the live test in Task 8 ran and its result, and anything that differed from this plan. Do not push or open a pull request unless asked.

---

## Spec coverage

How each part of the spec's step 5 is covered. "Ops" is `dns_record_ops_test.go`; "TF" is `dns_record_resource_test.go`.

| Spec requirement | Covered by |
|---|---|
| No write outside the resource's own path; only the three allowed reads | The fake's violations and bystander records, checked by `f.check` at the end of every Ops and TF test |
| Create, update, delete with state checks; update versus replace | TF `lifecycle` |
| Import equals created state | TF `lifecycle` (import step with `ImportStateVerify`) |
| Import with the customer-prefixed ID; shopper header | TF `importWithCustomer` |
| A second plan after apply is empty | Every TF test: the framework fails a step whose follow-up plan is not empty |
| Drift is shown and corrected | TF `drift` |
| Create fails when the group exists, with the import command | Ops `refuses when the group exists`, TF `createRefusesExistingRecords` |
| Two resources for one group: one fails | TF `twoResourcesForOneGroup` |
| Empty read removes from state; `UNKNOWN_DOMAIN`, 403, 401 keep it | Ops `TestReadGroup`, TF `drift` (deleted group), TF `readErrorsKeepTheResource` |
| Non-canonical configuration rejected with the canonical form | `validate_test.go`, TF `validation` |
| One unknown value does not hide a mistake in a known one | `validate_test.go` `TestValidateKnown`, TF `validation` (three cases with `terraform_data`) |
| Import rejects an ID with the wrong number of parts, an unsupported type, an empty customer or a non-canonical part | TF `importRejectsBadIDs` |
| Both provider halves send the same credential to the same base URL, from the environment alone | `mux_resources_test.go` |
| Required or rejected fields per type | `validate_test.go`, TF `validation` |
| Mixed TTLs: lowest stored, warning | Ops `mixed TTLs store the lowest and warn` (the warning), TF `drift` (last two steps: no change when the lowest is the configured TTL, an update when it is not) |
| Warning when `customer` is added after import | `TestCustomerAdded` tests the decision. That the warning reaches the user is not tested: Terraform's test framework does not expose warnings |
| Delete: 204, `RECORD_NOT_FOUND`, `UNKNOWN_DOMAIN` (with warning); other errors | Ops `TestDeleteGroup` |
| CAA round trip; `flags` 0 on the wire | `normalize_test.go`, Ops `TestCAAGroupRoundTrips`, TF `caaAndSRV` |
| Long-form IPv6 read as canonical, no change planned | Ops `TestReadGroup`, TF `longFormIPv6IsNotDrift` |
| SRV: one write at the plain name, read from the paged zone list, forbidden paths never used | Ops `TestSRVGroup...`, TF `caaAndSRV` |
| Read-back differs or fails: warning, state saved | Ops `TestCreateGroup` (two cases). State holds what was written; see departure 1 |
| Write reports failure but took effect; write fails and did not | Ops `TestCreateGroup` (two cases) |
| Nameservers not GoDaddy's: warning, one domain read, failed read is silent | `safety_test.go` `TestNameserverCache`, TF `domainIsReadOncePerRun` |
| Plain-HTTP base URL refused before any request | `safety_test.go` `TestBaseURLProblem`, TF `refusesAnUnencryptedBaseURL` |
| Underscore labels accepted; SRV name `_sip._tcp` rejected | `validate_test.go`, TF `validation` |
| Delete and create of one group do not interleave | Ops `TestCreateAndDeleteOfOneGroupDoNotInterleave` |
| Live test with `_tfacc-` prefix and zone snapshot | Task 8 (written; run by the user) |
| Documentation: example, import IDs, scopes, default records, canonical forms, `moved`, plan time | Task 9 |
| Not covered here | The old resource with a non-loopback HTTP `baseurl`; the sweeper; the version matrix. All listed under "What is in scope, and what is not" |
