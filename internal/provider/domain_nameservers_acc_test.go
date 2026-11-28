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
		_, notices, err := changeNameservers(context.Background(), client, "", domain, original, false)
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
