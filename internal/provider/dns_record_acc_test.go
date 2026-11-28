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
