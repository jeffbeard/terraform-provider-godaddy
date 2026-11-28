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
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS, true)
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
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, []string{"ns02.domaincontrol.com", "ns01.domaincontrol.com"}, true)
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
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS, true)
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
		previous, notices, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS, true)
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
		_, notices, err := changeNameservers(cancelled, f.client(t), "", fakeDomain, awsNS, true)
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
			_, _, err := changeNameservers(ctx, f.client(t), "", fakeDomain, awsNS, true)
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
		_, _, err := changeNameservers(ctx, f.client(t), "", "unknown.example", awsNS, true)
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
			previous, _, err := changeNameservers(context.Background(), f.client(t), "", fakeDomain, want, true)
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
	n := leftInPlace(fakeDomain, awsNS, goDaddyNS)
	if !strings.Contains(n.Detail, "ns-1.awsdns-01.org, ns-2.awsdns-02.net") || !strings.Contains(n.Detail, fakeDomain) || !strings.Contains(n.Detail, "created they were ns01.domaincontrol.com, ns02.domaincontrol.com") {
		t.Errorf("detail = %q", n.Detail)
	}
	if n := leftInPlace(fakeDomain, awsNS, nil); !strings.Contains(n.Detail, "was imported") {
		t.Errorf("detail after an import = %q", n.Detail)
	}
}

func TestNotServedByGoDaddy(t *testing.T) {
	if got := notServedByGoDaddy(fakeDomain, []string{"ns1.example.net", "NS02.DOMAINCONTROL.COM."}); got != nil {
		t.Errorf("one GoDaddy nameserver is enough, got %v", got)
	}
	got := notServedByGoDaddy(fakeDomain, awsNS)
	if len(got) != 1 || !strings.Contains(got[0].Detail, "are not served") || !strings.Contains(got[0].Detail, awsNS[0]) {
		t.Errorf("got %v, want one warning that names the nameservers", got)
	}
}

// Without adopt a change is sent even when the read says there is nothing to
// change: straight after an earlier change that read is stale.
func TestChangeNameserversWithoutAdoptAlwaysSends(t *testing.T) {
	fastPolls(t)
	f := nameserverFake(t)
	f.lag = nameserverPolls + 1 // the first change never shows during its wait
	client := f.client(t)
	if _, notices, err := changeNameservers(context.Background(), client, "", fakeDomain, awsNS, false); err != nil || len(notices) != 1 {
		t.Fatalf("notices = %v, err = %v, want the change accepted and not confirmed", notices, err)
	}
	f.mu.Lock()
	f.lag = 0
	f.mu.Unlock()
	// Reads still show GoDaddy's nameservers, but the domain is on its way to awsNS.
	if _, _, err := changeNameservers(context.Background(), client, "", fakeDomain, goDaddyNS, false); err != nil {
		t.Fatal(err)
	}
	if got := f.count("PATCH " + domainPath); got != 2 {
		t.Errorf("%d changes sent, want 2: the second must not be skipped on a stale read", got)
	}
	if found, _ := readNameservers(context.Background(), client, "", fakeDomain); !sameNameservers(found, goDaddyNS) {
		t.Errorf("the domain ended on %v, want %v", found, goDaddyNS)
	}
}
