package netutil

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestResolveGitHubExactTagRejectsMismatchedVersionAndRedirect(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		response string
		ok       bool
	}{
		{"matching tag", http.StatusOK, `{"tag_name":"v0.4.7"}`, true},
		{"newest tag", http.StatusOK, `{"tag_name":"v0.5.4"}`, false},
		{"redirect", http.StatusFound, "", false},
		{"missing", http.StatusNotFound, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			client := &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.String() != "https://api.github.com/repos/joeseesun/sip/releases/tags/v0.4.7" {
					t.Fatalf("looked up a different release: %s", req.URL)
				}
				return &http.Response{
					StatusCode: tc.status,
					Header:     http.Header{"Location": []string{"https://api.github.com/repos/joeseesun/sip/releases/latest"}},
					Body:       io.NopCloser(strings.NewReader(tc.response)),
				}, nil
			})}
			_, err := resolveGitHubExactTag(t.Context(), client, "joeseesun/sip", "", "v0.4.7")
			if (err == nil) != tc.ok || requests != 1 {
				t.Fatalf("unexpected lookup result: %v (%d requests)", err, requests)
			}
			if tc.status == http.StatusNotFound && !errors.Is(err, ErrGitHubReleaseNotFound) {
				t.Fatalf("missing release should be identifiable: %v", err)
			}
		})
	}
}
