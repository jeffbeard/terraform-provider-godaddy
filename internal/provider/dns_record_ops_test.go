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
		for _, want := range []string{"203.0.113.9", "terraform import ADDRESS 'example.org/A/www'", "tofu import ADDRESS 'example.org/A/www'", "_domainconnect"} {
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

	t.Run("a write GoDaddy refuses is an error that does not suggest anything was written", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		f.reply("PUT "+wwwPath, fakeReply{status: http.StatusUnprocessableEntity, body: problemJSON("DUPLICATE_RECORD", "conflicts with another record")})
		_, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err == nil || !strings.Contains(err.Error(), "DUPLICATE_RECORD") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "may have been written") {
			t.Errorf("a refusal was reported as a possible write: %v", err)
		}
		if got := f.get("A", "www"); len(got) != 0 {
			t.Errorf("group exists: %+v", got)
		}
		f.check(t)
	})

	t.Run("a write that fails without a refusal says the group may have been written", func(t *testing.T) {
		f := newFakeGoDaddy(t, "A/www")
		// 408 is not retried by the client and is not a refusal.
		f.reply("PUT "+wwwPath, fakeReply{status: http.StatusRequestTimeout})
		_, err := createGroup(ctx, f.client(t), wwwGroup("192.0.2.1"))
		if err == nil || !strings.Contains(err.Error(), "may have been written") || !strings.Contains(err.Error(), "example.org/A/www") {
			t.Fatalf("err = %v", err)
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

func TestRefused(t *testing.T) {
	status := func(code int) error { return &api.APIError{Status: code} }
	for _, code := range []int{400, 401, 403, 404, 409, 422} {
		if !refused(status(code)) {
			t.Errorf("%d was not treated as a refusal", code)
		}
	}
	for _, code := range []int{408, 429, 500, 502, 503} {
		if refused(status(code)) {
			t.Errorf("%d was treated as a refusal; the write may have happened", code)
		}
	}
	if refused(context.DeadlineExceeded) {
		t.Error("a transport failure was treated as a refusal")
	}
}
