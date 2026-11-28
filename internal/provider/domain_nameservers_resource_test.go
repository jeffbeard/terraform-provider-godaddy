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
