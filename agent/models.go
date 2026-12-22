package main

type Resource struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Target   string `json:"target"`
	Port     int    `json:"port"`
}

type TunnelSpec struct {
	ResourceID int
	LocalPort  int
}

type TunnelBinding struct {
	Resource  Resource
	LocalPort int
}
