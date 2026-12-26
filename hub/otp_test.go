package main

import (
	_ "embed"
	"encoding/json"
	"testing"
)

// The same file is in the phone app's tests (elremeithi/shelf), whose Otp.java has to find the same.
//
//go:embed otp_cases.json
var otpCases []byte

func TestOTPCases(t *testing.T) {
	var cases []struct{ Code, Text string }
	if err := json.Unmarshal(otpCases, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := detectOTP(c.Text, nil); got != c.Code {
			t.Errorf("%q: found %q, not %q", c.Text, got, c.Code)
		}
	}
}
