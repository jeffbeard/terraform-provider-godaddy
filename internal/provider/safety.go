package provider

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/n3integration/terraform-provider-godaddy/api"
)

// providerData is what the provider hands to each resource when it is
// configured.
type providerData struct {
	client  *api.Client
	baseURL string

	// nameservers is shared by every resource of one provider instance, so
	// a domain's nameservers are read once per run, not once per resource.
	nameservers *nameserverCache
}

// baseURLProblem returns why raw must not be used as the base URL, or "" if
// it may be. The token goes out with every request, so the URL has to be
// HTTPS. Plain HTTP is allowed only to this machine, which is how the tests
// reach their fake server.
func baseURLProblem(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Sprintf("baseurl %q is not a URL: %s", raw, err)
	}
	if u.Scheme == "https" {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return ""
	}
	return fmt.Sprintf("baseurl is %q, which is not HTTPS. godaddy_dns_record will not send the API token over an unencrypted connection. Use an https:// URL, or remove baseurl to use GoDaddy's production API.", raw)
}

// keyedMutex is a set of locks, one per key, created on first use.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// lock takes the lock for key and returns the function that releases it.
func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*sync.Mutex{}
	}
	l, ok := k.locks[key]
	if !ok {
		l = &sync.Mutex{}
		k.locks[key] = l
	}
	k.mu.Unlock()

	l.Lock()
	return l.Unlock
}

// groupLocks serialises create, update and delete of one record group within
// this process. It does not protect against another Terraform run or a
// change made in GoDaddy's console.
var groupLocks keyedMutex

// goDaddyNameserverSuffix ends the name of every nameserver GoDaddy runs.
const goDaddyNameserverSuffix = ".domaincontrol.com"

// nameserverCache remembers, for each domain, whether its nameservers are
// GoDaddy's.
type nameserverCache struct {
	mu      sync.Mutex
	entries map[string]*nameserverEntry
}

type nameserverEntry struct {
	once      sync.Once
	elsewhere bool
}

// servedElsewhere reports whether the domain's nameservers were read and none
// of them is GoDaddy's. In that case GoDaddy still answers for the zone's
// records, but no resolver asks it. A failed read reports false: the caller
// only uses this to warn, and must not fail because of it.
func (c *nameserverCache) servedElsewhere(ctx context.Context, client *api.Client, customer, domain string) bool {
	key := customer + "/" + strings.ToLower(domain)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*nameserverEntry{}
	}
	entry, ok := c.entries[key]
	if !ok {
		entry = &nameserverEntry{}
		c.entries[key] = entry
	}
	c.mu.Unlock()

	entry.once.Do(func() {
		nameservers, err := client.GetNameservers(ctx, customer, domain)
		if err != nil || len(nameservers) == 0 {
			return
		}
		for _, ns := range nameservers {
			if strings.HasSuffix(canonicalHost(ns), goDaddyNameserverSuffix) {
				return
			}
		}
		entry.elsewhere = true
	})
	return entry.elsewhere
}
