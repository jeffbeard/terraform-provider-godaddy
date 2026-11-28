package provider

import (
	"context"
	"net/http"
	"testing"
)

func TestBaseURLProblem(t *testing.T) {
	safe := []string{
		"https://api.godaddy.com",
		"https://api.ote-godaddy.com",
		"http://127.0.0.1:8080",
		"http://localhost:8080",
		"http://[::1]:8080",
	}
	for _, u := range safe {
		if p := baseURLProblem(u); p != "" {
			t.Errorf("%s was refused: %s", u, p)
		}
	}
	unsafe := []string{
		"http://api.godaddy.com",
		"http://192.0.2.10",
		"http://localhost.example.org",
		"ftp://api.godaddy.com",
	}
	for _, u := range unsafe {
		if p := baseURLProblem(u); p == "" {
			t.Errorf("%s was accepted", u)
		}
	}
}

func TestNameserverCache(t *testing.T) {
	ctx := context.Background()
	const domainPath = "GET /v1/domains/example.org"

	t.Run("GoDaddy's nameservers, in any case, give no warning", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		cache := &nameserverCache{}
		if cache.servedElsewhere(ctx, f.client(t), "", fakeDomain) {
			t.Error("warned about GoDaddy's own nameservers")
		}
	})

	t.Run("other nameservers warn, and the domain is read once", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		f.nameservers = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
		cache := &nameserverCache{}
		client := f.client(t)
		for i := 0; i < 3; i++ {
			if !cache.servedElsewhere(ctx, client, "", fakeDomain) {
				t.Error("no warning for nameservers that are not GoDaddy's")
			}
		}
		if n := f.count(domainPath); n != 1 {
			t.Errorf("the domain was read %d times, want 1", n)
		}
	})

	t.Run("a failed read gives no warning and is not repeated", func(t *testing.T) {
		f := newFakeGoDaddy(t)
		f.nameservers = []string{"ns-1.awsdns-01.org", "ns-2.awsdns-02.net"}
		f.reply(domainPath, fakeReply{status: http.StatusForbidden, body: problemJSON("ACCESS_DENIED", "no")})
		cache := &nameserverCache{}
		client := f.client(t)
		for i := 0; i < 2; i++ {
			if cache.servedElsewhere(ctx, client, "", fakeDomain) {
				t.Error("warned although the domain could not be read")
			}
		}
		if n := f.count(domainPath); n != 1 {
			t.Errorf("the domain was read %d times, want 1", n)
		}
	})
}

func TestKeyedMutexSerialisesOneKeyOnly(t *testing.T) {
	var locks keyedMutex
	unlockA := locks.lock("a")

	other := make(chan struct{})
	go func() {
		locks.lock("b")()
		close(other)
	}()
	<-other // a different key is not blocked

	same := make(chan struct{})
	go func() {
		locks.lock("a")()
		close(same)
	}()
	select {
	case <-same:
		t.Fatal("the same key was locked twice at once")
	default:
	}
	unlockA()
	<-same
}
