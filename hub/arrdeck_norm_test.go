package main

import "testing"

// Addresses copied from a web page or a chat can carry invisible characters.
func TestNormURLInvisible(t *testing.T) {
	for _, in := range []string{"https:\u200b//mangaharbor.example.com/", "\ufeffhttps://mangaharbor.example.com", " https://mangaharbor\u200b.example.com\u00a0", "https://mangaharbor.example.com\u2060"} {
		if got := normURL(in); got != "https://mangaharbor.example.com" {
			t.Errorf("%q -> %q", in, got)
		}
	}
	for _, in := range []string{"https:://mangaharbor.example.com", "https:/mangaharbor.example.com", "https:///mangaharbor.example.com/", "HTTPS://mangaharbor.example.com", "https//mangaharbor.example.com"} {
		if got := normURL(in); got != "https://mangaharbor.example.com" {
			t.Errorf("%q -> %q", in, got)
		}
	}
	if normURL("http:://192.168.1.71:3000") != "http://192.168.1.71:3000" {
		t.Error("http")
	}
	if normURL("192.168.1.71:3000/") != "http://192.168.1.71:3000" {
		t.Error("plain address")
	}
}
