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
// this name: those records have to be imported. The read and the write are
// separate requests, and GoDaddy has no conditional write. Records of this
// type at this name that are added between the two, by another Terraform run
// or in GoDaddy's console, are overwritten. The lock covers this process
// only.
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
  tofu import ADDRESS '%s'        (OpenTofu)

where ADDRESS is the address of this resource, such as godaddy_dns_record.example. Then plan, and change the configuration until the plan shows what you intend.

A new GoDaddy domain comes with default records: an A record at "@", and CNAME records at "www" and "_domainconnect". They must be imported in the same way before they can be managed`,
			want.Type, want.Name, want.Domain, describe(found), want.importID(), want.importID())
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
		if refused(writeErr) {
			return nil, explain(want, writeErr)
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

// refused reports whether err is GoDaddy turning a request down, so that
// nothing was written. That is a 4xx answer, apart from 408 and 429, which
// say the request was not dealt with rather than that it was rejected. A
// transport failure or a 5xx is not a refusal: the write may have happened.
func refused(err error) bool {
	var apiErr *api.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Status >= 400 && apiErr.Status < 500 &&
		apiErr.Status != http.StatusRequestTimeout && apiErr.Status != http.StatusTooManyRequests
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
