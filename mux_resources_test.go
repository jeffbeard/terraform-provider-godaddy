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
