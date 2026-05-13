package server

import "testing"

func TestValidRequestID(t *testing.T) {
	if !validRequestID("req_abc-123") {
		t.Fatal("expected valid request id")
	}
	if validRequestID("bad id") {
		t.Fatal("space must be rejected")
	}
	if validRequestID("\n") {
		t.Fatal("control char must be rejected")
	}
}
