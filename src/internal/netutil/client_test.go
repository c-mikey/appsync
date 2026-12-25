package netutil

import "testing"

func TestIsLoopbackHost(t *testing.T) {
	if !IsLoopbackHost("127.0.0.1:18765") || !IsLoopbackHost("localhost:8080") || !IsLoopbackHost("[::1]:9000") {
		t.Fatal("expected loopback hosts to match")
	}
	if IsLoopbackHost("github.com:443") || IsLoopbackHost("192.168.1.10:18765") {
		t.Fatal("expected non-loopback hosts not to match")
	}
}
