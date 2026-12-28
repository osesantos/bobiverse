package replicant

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
)

type loopbackOnly struct{ next http.RoundTripper }

func (t loopbackOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if ip := net.ParseIP(r.URL.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("test tried to reach %s: only loopback servers are allowed in tests", r.URL.Host)
	}
	return t.next.RoundTrip(r)
}

// TestMain blocks every non-loopback request so no test can touch the real Replicant Space API.
func TestMain(m *testing.M) {
	http.DefaultTransport = loopbackOnly{next: http.DefaultTransport}
	os.Exit(m.Run())
}
