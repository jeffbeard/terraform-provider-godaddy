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
				// The imported state matches the configuration: applying
				// it changes nothing. (Not PlanOnly: the test framework
				// skips Check on a plan-only step.)
				Config:           config(f.URL, body),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionNoop),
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
				// (Not PlanOnly: the test framework skips Check on a
				// plan-only step.)
				Config:           config(f.URL, wwwConfig),
				ConfigPlanChecks: expectAction("godaddy_dns_record.www", plancheck.ResourceActionNoop),
				Check:            resource.TestCheckResourceAttr("godaddy_dns_record.www", "id", "example.org/A/www"),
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
		"example.org/MX":            "must be domain/type/name",
		"a/b/example.org/MX/@":      "must be domain/type/name",
		"/example.org/MX/@":         "customer is empty",
		"Example.org/MX/@":          `as "example.org"`,
		"example.org/NS/@":          "NS records are not managed",
		"example.org/MX/MAIL":       `as "mail"`,
		"example.org/CNAME/@":       "A CNAME cannot be at",
		"example.org/SRV/_sip._tcp": "their own fields",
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
