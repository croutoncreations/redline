package grokbot

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ValidateWebhookURL requires HTTPS, or HTTP only for a loopback host, before
// Redline sends the webhook bearer and per-job callback token.
func ValidateWebhookURL(raw string) error {
	return validateTransportURL(raw, "webhook URL")
}

// ValidateStatusURL applies the same transport rule to callback_store.status_url.
func ValidateStatusURL(raw string) error {
	return validateTransportURL(raw, "status_url")
}

// ValidateCallbackOrigin requires callback_base_url to be an origin: scheme,
// host, and an optional trailing slash. Query, fragment, userinfo, and any
// other path would make the appended callback route miss Redline.
func ValidateCallbackOrigin(raw string) error {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("callback_base_url must be an http(s) origin")
	}
	// RawQuery and Fragment stay empty for a trailing "?" or "#", but the
	// delimiter would still turn the appended callback route into query text.
	if parsed.ForceQuery || parsed.RawQuery != "" || parsed.Fragment != "" || strings.Contains(trimmed, "#") {
		return fmt.Errorf("callback_base_url must be an http(s) origin")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return fmt.Errorf("callback_base_url must be an http(s) origin")
	}
	return validateTransportURL(raw, "callback_base_url")
}

func validateTransportURL(raw, field string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%s must be an https URL", field)
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return fmt.Errorf("%s must be https, or http on a loopback host", field)
	default:
		return fmt.Errorf("%s must be an https URL", field)
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
