package ai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAPIEndpointRules(t *testing.T) {
	for _, base := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:8080/v1", "http://localhost/v1", "https://vendor.example/api/v1"} {
		if err := ValidateAPIEndpoint(base); err != nil {
			t.Errorf("valid endpoint %s: %v", base, err)
		}
	}
	for _, base := range []string{"", "https://", "https://user:pass@api.example", "http://localhost.vendor.example", "http://vendor.example/127.0.0.1", "https://api.example?q=key", "https://api.example#frag", "http://localhost:99999", "file:///localhost"} {
		if ValidateAPIEndpoint(base) == nil {
			t.Errorf("bad endpoint allowed: %s", base)
		}
	}
	p := NewOpenAICompatProvider(OpenAICompatConfig{BaseURL: "https://api.example/localhost"})
	if p.HealthCheck(t.Context()).Available {
		t.Fatal("remote endpoint mistaken for local server")
	}
}

func TestAPIConnectionNoRedirectOrCredentialEcho(t *testing.T) {
	const secret = "test-private-token"
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer target.Close()
	for _, test := range []struct {
		status int
		body   string
		ok     bool
	}{
		{307, "", false}, {404, secret, false}, {500, secret, false}, {200, `{"error":{"message":"` + secret + `"}}`, false},
		{200, `{"choices":[{"message":{"content":"` + secret + `"}}]}`, false},
		{200, `{"choices":[{"message":{"content":"  "}}]}`, false},
		{200, `{"choices":[{"message":{"content":"OK"}}]}`, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+secret || r.URL.Path != "/v1/chat/completions" {
				t.Error("missing test request")
			}
			if test.status == 307 {
				w.Header().Set("Location", target.URL)
			}
			w.WriteHeader(test.status)
			fmt.Fprint(w, test.body)
		}))
		p := NewOpenAICompatProvider(OpenAICompatConfig{BaseURL: server.URL + "/v1", APIKey: secret})
		res := p.TestConnection(t.Context())
		server.Close()
		if res.Success != test.ok || strings.Contains(res.Message+res.Reply, secret) || calls.Load() != 0 {
			t.Errorf("unexpected response status %d", test.status)
		}
	}
}
