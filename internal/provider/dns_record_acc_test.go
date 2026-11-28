package provider

import (
	"context"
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
// and one SRV group under a random _tfacc- name, and fails if any other
// record in the zone is different afterwards.
//
// The SRV group is there because it is read differently from every other
// type: from the whole-zone list, filtered by type and name. No probe saw an
// SRV record in that list, so this test is the first check that the read
// finds what the resource wrote.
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
	const srvAddress = "godaddy_dns_record.srv"
	body := func(ttl int, values ...string) string {
		var records strings.Builder
		for _, v := range values {
			fmt.Fprintf(&records, "\n  record {\n    data = %q\n  }", v)
		}
		txt := fmt.Sprintf("resource \"godaddy_dns_record\" \"acc\" {\n  domain = %q\n  type   = \"TXT\"\n  name   = %q\n  ttl    = %d\n%s\n}\n",
			domain, name, ttl, records.String())
		srv := fmt.Sprintf("resource \"godaddy_dns_record\" \"srv\" {\n  domain = %q\n  type   = \"SRV\"\n  name   = %q\n  ttl    = %d\n\n  record {\n    data     = \"sip.example.net\"\n    priority = 1\n    weight   = 0\n    port     = 5060\n    service  = \"_sip\"\n    protocol = \"_tcp\"\n  }\n}\n",
			domain, name, ttl)
		return txt + "\n" + srv
	}

	// A step that fails can leave the groups behind, so delete them at the
	// end whatever happened. A run that is killed never gets here; the
	// leftover check below is what makes that visible on the next run.
	t.Cleanup(func() {
		for _, recordType := range []string{"TXT", "SRV"} {
			err := client.DeleteRecordGroup(context.Background(), "", domain, recordType, name)
			if err != nil && !api.IsRecordNotFound(err) {
				t.Errorf("cleaning up the %s test group at %s: %s", recordType, name, err)
			}
		}
	})

	before := zoneExcept(t, client, domain, name)
	for _, line := range before {
		if fields := strings.Fields(line); len(fields) > 1 && strings.HasPrefix(fields[1], accPrefix) {
			t.Logf("left over from an earlier run, delete it by hand: %s", line)
		}
	}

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
					resource.TestCheckResourceAttr(srvAddress, "id", domain+"/SRV/"+name),
					resource.TestCheckResourceAttr(srvAddress, "record.#", "1"),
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
			{
				ResourceName:      srvAddress,
				ImportState:       true,
				ImportStateId:     domain + "/SRV/" + name,
				ImportStateVerify: true,
			},
		},
	})

	after := zoneExcept(t, client, domain, name)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("records other than those at %s changed\nbefore: %v\nafter:  %v", name, before, after)
	}
	for _, recordType := range []string{"TXT", "SRV"} {
		if left, err := client.GetRecordGroup(t.Context(), "", domain, recordType, name); err != nil || len(left) != 0 {
			t.Errorf("the %s test group was not destroyed: %+v, err = %v", recordType, left, err)
		}
	}
}
