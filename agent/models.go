package main

import "strings"

type Resource struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	AgentProtocol string `json:"agentProtocol"`
	Target        string `json:"target"`
	Port          int    `json:"port"`
}

// carried returns the protocol that the tunnel carries.
func (r Resource) carried() string {
	if strings.EqualFold(r.Protocol, "agent") {
		return r.AgentProtocol
	}
	return r.Protocol
}

type TunnelSpec struct {
	ResourceID int
	LocalPort  int
}

type TunnelBinding struct {
	Resource  Resource
	LocalPort int
}
