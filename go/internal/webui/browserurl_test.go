package webui

import (
	"net"
	"testing"
)

func TestBrowserURL(t *testing.T) {
	for ip, want := range map[string]string{
		"0.0.0.0": "http://localhost:8090/", "::": "http://localhost:8090/", "127.0.0.1": "http://localhost:8090/",
		"127.0.0.5": "http://127.0.0.5:8090/", "192.168.1.2": "http://192.168.1.2:8090/", "fd00::1": "http://[fd00::1]:8090/",
	} {
		if got := browserURL(&net.TCPAddr{IP: net.ParseIP(ip), Port: 8090}); got != want {
			t.Errorf("%s: %s", ip, got)
		}
	}
}
