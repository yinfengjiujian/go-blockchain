package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExtractClientIPCloudflareLoopbackOnly(t *testing.T) {
	// Loopback (cloudflared) trusts CF-Connecting-IP
	req1 := httptest.NewRequest(http.MethodPost, "/faucet", nil)
	req1.RemoteAddr = "127.0.0.1:54321"
	req1.Header.Set("CF-Connecting-IP", "203.0.113.42")
	assert.Equal(t, "203.0.113.42", extractClientIP(req1))

	// Non-loopback client cannot spoof CF-Connecting-IP
	req2 := httptest.NewRequest(http.MethodPost, "/faucet", nil)
	req2.RemoteAddr = "198.51.100.7:12345"
	req2.Header.Set("CF-Connecting-IP", "203.0.113.42")
	assert.Equal(t, "198.51.100.7", extractClientIP(req2))
}
