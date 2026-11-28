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
		fmt.Sprintf("The nameservers set for %s are %s. None of them is GoDaddy's, so the DNS records held at GoDaddy for this domain are not served once the change takes effect. The new DNS host must already serve the zone.",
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
// With adopt, nothing is sent when the nameservers found first are already
// want. Only create passes it. Anything that undoes an earlier change must
// not: a read made soon after a change still shows the old nameservers, so
// "already what is wanted" can be a stale answer.
//
// Once GoDaddy has accepted the change there is no error result, only
// notices. An error would leave a create without state. The next apply would
// then create again and record the new nameservers as the previous ones, and
// the value kept for rollback would be lost.
func changeNameservers(ctx context.Context, client *api.Client, customer, domain string, want []string, adopt bool) (previous []string, notices []notice, err error) {
	unlock := nameserverLocks.lock(customer + "/" + domain)
	defer unlock()

	previous, err = readNameservers(ctx, client, customer, domain)
	if err != nil {
		return nil, nil, err
	}
	if adopt && sameNameservers(previous, want) {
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
func leftInPlace(domain string, nameservers, previous []string) notice {
	before := "This resource was imported, so it did not record the nameservers the domain had before."
	if len(previous) > 0 {
		before = "When this resource was created they were " + strings.Join(previous, ", ") + "."
	}
	return notice{
		"The nameservers were not changed",
		fmt.Sprintf("Destroying godaddy_domain_nameservers only stops Terraform managing the nameservers of %s. They are still %s. %s To change them, do it in GoDaddy's console or with another godaddy_domain_nameservers resource.",
			domain, strings.Join(nameservers, ", "), before),
	}
}
