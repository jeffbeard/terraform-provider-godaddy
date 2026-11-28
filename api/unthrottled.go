package api

import "net/http"

// Unthrottled returns a copy of the client that does not wait a second
// between requests. It exists for tests that run against a fake server on
// this machine. The provider never calls it: GoDaddy limits requests per
// credential, and the throttle is what keeps the provider under that limit.
func (c *Client) Unthrottled() *Client {
	clone := *c
	clone.client = &http.Client{
		Timeout:   c.client.Timeout,
		Transport: http.DefaultTransport,
	}
	return &clone
}
