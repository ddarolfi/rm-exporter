package backend

import (
	"net"
	"regexp"
	"strings"
)

func IsIpValid(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil
}

var hostnameRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]{0,252})[a-zA-Z0-9]$|^[a-zA-Z0-9]$`)

// IsHostValid reports whether s looks like an IP address or a hostname
// (e.g. "10.11.99.1", "remarkable.local", "rm2.tailnet.ts.net").
func IsHostValid(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if IsIpValid(s) {
		return true
	}
	return hostnameRe.MatchString(s)
}
