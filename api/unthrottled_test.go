package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUnthrottledClientDoesNotWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	throttled, err := NewClient(srv.URL, Credentials{Token: "unthrottled-test"})
	if err != nil {
		t.Fatal(err)
	}
	c := throttled.Unthrottled()

	start := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := c.GetRecordGroup(context.Background(), "", "example.org", "A", "www"); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("three requests took %s; the throttle is still in place", d)
	}
	if throttled.client.Transport == c.client.Transport {
		t.Error("Unthrottled changed nothing: both clients share a transport")
	}
}
