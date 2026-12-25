//go:build linux

package hostsecurity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// DockerPublished reads running containers' published host ports from the local
// Docker daemon. The caller must keep the previous exposure snapshot if this
// query fails. Container-internal ports without PublicPort are not exposed.
func DockerPublished(ctx context.Context, socket string) ([]Listener, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/containers/json", nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("read Docker published ports: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("read Docker published ports: HTTP %d", response.StatusCode)
	}
	return parseDockerPorts(io.LimitReader(response.Body, 16<<20))
}

func parseDockerPorts(input io.Reader) ([]Listener, error) {
	var containers []struct {
		Ports []struct {
			IP         string `json:"IP"`
			PublicPort uint16 `json:"PublicPort"`
			Type       string `json:"Type"`
		} `json:"Ports"`
	}
	decoder := json.NewDecoder(input)
	if err := decoder.Decode(&containers); err != nil {
		return nil, fmt.Errorf("invalid Docker port list: %w", err)
	}
	if containers == nil {
		return nil, fmt.Errorf("invalid Docker port list: expected array")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("invalid Docker port list: trailing data")
	}
	var listeners []Listener
	for _, container := range containers {
		for _, port := range container.Ports {
			if port.PublicPort == 0 {
				continue
			}
			ip, err := netip.ParseAddr(port.IP)
			if err != nil || (port.Type != "tcp" && port.Type != "udp") {
				return nil, fmt.Errorf("invalid Docker published port")
			}
			listeners = append(listeners, Listener{Protocol: port.Type, Address: ip.Unmap(), Port: port.PublicPort, familySpecific: true})
		}
	}
	return listeners, nil
}
