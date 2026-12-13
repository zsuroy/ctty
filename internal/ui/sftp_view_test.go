package ui

import (
	"testing"
)

func TestPortForwardValidateBeforeSubmit(t *testing.T) {
	m := &portForwardModel{typeVal: "local", localPortVal: "8080", remotePortVal: "80"}
	if got := m.validateBeforeSubmit(); got != "" {
		t.Fatalf("valid form rejected: %s", got)
	}
	m.localPortVal = "abc"
	if got := m.validateBeforeSubmit(); got == "" {
		t.Fatal("invalid local port accepted")
	}
	m.localPortVal = "8080"
	m.remotePortVal = "99999"
	if got := m.validateBeforeSubmit(); got == "" {
		t.Fatal("out-of-range remote port accepted")
	}
	m.typeVal = "dynamic"
	m.remotePortVal = ""
	if got := m.validateBeforeSubmit(); got != "" {
		t.Fatalf("dynamic forward should not need remote port: %s", got)
	}
}
