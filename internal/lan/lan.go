// Package lan finds the address other devices on the home network use to reach this host.
package lan

import (
	"fmt"
	"net"
)

// fallbackTarget is a TEST-NET-1 address: only the routing table is consulted, nothing is sent.
const fallbackTarget = "192.0.2.1:9"

// Address returns the local IPv4 address of the interface that routes to target
// (e.g. "192.168.1.20:8001" for the TV). On a phone this is its Wi-Fi address.
// Connecting a UDP socket sends no packets, and unlike net.Interfaces it works on
// Android 11+, where apps may not enumerate network interfaces.
func Address(target string) (net.IP, error) {
	if target == "" {
		target = fallbackTarget
	}
	conn, err := net.Dial("udp4", target)
	if err != nil {
		return nil, fmt.Errorf("find LAN address: %w", err)
	}
	defer func() { _ = conn.Close() }()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil || addr.IP.IsUnspecified() {
		return nil, fmt.Errorf("find LAN address: no route to %s", target)
	}
	return addr.IP, nil
}
