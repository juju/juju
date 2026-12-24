// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package acl

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/canonical/lxd/shared/api"
	"github.com/juju/collections/set"

	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/network/firewall"
)

// EncodeIngressRules creates an enabled LXD allow rule for each port range
// and source CIDR. Juju's implicit sources cover both IP families.
// Callers editing an ACL must retain the original entries to preserve their
// logging settings and descriptions.
func EncodeIngressRules(rules firewall.IngressRules) ([]api.NetworkACLRule, error) {
	byPort := make(sourcesByPort)
	for _, rule := range rules {
		ports := rule.PortRange
		if err := ports.Validate(); err != nil {
			return nil, err
		}
		ports.Protocol = strings.ToLower(ports.Protocol)
		if len(rule.SourceCIDRs) == 0 {
			byPort.add(ports, firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR)
		}
		for source := range rule.SourceCIDRs {
			_, subnet, err := net.ParseCIDR(source)
			if err != nil {
				return nil, fmt.Errorf("invalid ingress source CIDR %q: %w", source, err)
			}
			byPort.add(ports, subnet.String())
		}
	}

	var entries []api.NetworkACLRule
	for _, rule := range byPort.rules() {
		ports := rule.PortRange
		for _, source := range rule.SourceCIDRs.SortedValues() {
			entry := api.NetworkACLRule{
				State: "enabled", Action: "allow", Protocol: ports.Protocol, Source: source,
			}
			if ports.Protocol == "icmp" {
				entry.Protocol = "icmp4"
				if strings.Contains(source, ":") {
					entry.Protocol = "icmp6"
				}
			} else {
				entry.DestinationPort = strconv.Itoa(ports.FromPort)
				if ports.FromPort != ports.ToPort {
					entry.DestinationPort += "-" + strconv.Itoa(ports.ToPort)
				}
			}
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// DecodeIngressRules reads effective permissions from the supplied ingress
// entries. Callers select the entries they own. The result is sorted with
// one rule per port range and canonical source CIDRs. Disabled entries grant
// no access. Active entries must describe Juju port ranges with IP or CIDR
// sources. Unsupported match conditions return an error.
func DecodeIngressRules(entries []api.NetworkACLRule) (firewall.IngressRules, error) {
	byPort := make(sourcesByPort)
	for i, entry := range entries {
		switch entry.State {
		case "disabled":
			continue
		case "enabled", "logged":
		default:
			// LXD requires an explicit state for every rule.
			return nil, fmt.Errorf("ingress entry %d: unknown state %q", i, entry.State)
		}
		if entry.Action != "allow" || entry.Destination != "" ||
			entry.SourcePort != "" || entry.ICMPType != "" || entry.ICMPCode != "" {
			return nil, fmt.Errorf("ingress entry %d: unsupported action or match conditions: %+v", i, entry)
		}
		ports, err := destinationPorts(entry)
		if err != nil {
			return nil, fmt.Errorf("ingress entry %d: %w", i, err)
		}
		sources, err := sourceCIDRs(entry)
		if err != nil {
			return nil, fmt.Errorf("ingress entry %d: %w", i, err)
		}
		for _, portRange := range ports {
			byPort.add(portRange, sources...)
		}
	}
	return byPort.rules(), nil
}

func destinationPorts(entry api.NetworkACLRule) ([]network.PortRange, error) {
	switch entry.Protocol {
	case "icmp4", "icmp6":
		if entry.DestinationPort != "" {
			return nil, fmt.Errorf("unexpected destination port %q for %s", entry.DestinationPort, entry.Protocol)
		}
		return []network.PortRange{{Protocol: "icmp", FromPort: -1, ToPort: -1}}, nil
	case "tcp", "udp":
	default:
		return nil, fmt.Errorf("unsupported protocol %q", entry.Protocol)
	}
	if entry.DestinationPort == "" {
		// An omitted LXD port filter matches every port, including zero.
		return []network.PortRange{{Protocol: entry.Protocol, FromPort: 0, ToPort: 65535}}, nil
	}
	var result []network.PortRange
	for item := range strings.SplitSeq(entry.DestinationPort, ",") {
		port := strings.TrimSpace(item)
		portRange, err := network.ParsePortRange(port + "/" + entry.Protocol)
		// Juju's parser also accepts the standalone port token "icmp".
		if err != nil || portRange.Protocol != entry.Protocol {
			return nil, fmt.Errorf("invalid %s destination port %q", entry.Protocol, port)
		}
		result = append(result, portRange)
	}
	return result, nil
}

func sourceCIDRs(entry api.NetworkACLRule) ([]string, error) {
	if entry.Source == "" {
		switch entry.Protocol {
		case "icmp4":
			return []string{firewall.AllNetworksIPV4CIDR}, nil
		case "icmp6":
			return []string{firewall.AllNetworksIPV6CIDR}, nil
		default:
			return []string{firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR}, nil
		}
	}

	var result []string
	for item := range strings.SplitSeq(entry.Source, ",") {
		source := strings.TrimSpace(item)
		// LXD also accepts individual addresses as source subjects.
		if ip := net.ParseIP(source); ip != nil {
			if ip.To4() != nil {
				source = ip.String() + "/32"
			} else {
				source = ip.String() + "/128"
			}
		}
		_, subnet, err := net.ParseCIDR(source)
		if err != nil {
			return nil, fmt.Errorf("unsupported source %q: %w", source, err)
		}
		ipv4 := subnet.IP.To4() != nil
		if (entry.Protocol == "icmp4" && !ipv4) || (entry.Protocol == "icmp6" && ipv4) {
			return nil, fmt.Errorf("source %q has the wrong address family for %s", source, entry.Protocol)
		}
		result = append(result, subnet.String())
	}
	return result, nil
}

type sourcesByPort map[network.PortRange]set.Strings

func (s sourcesByPort) add(ports network.PortRange, sources ...string) {
	if s[ports] == nil {
		s[ports] = set.NewStrings()
	}
	for _, source := range sources {
		s[ports].Add(source)
	}
}

func (s sourcesByPort) rules() firewall.IngressRules {
	var rules firewall.IngressRules
	for ports, sources := range s {
		rules = append(rules, firewall.IngressRule{PortRange: ports, SourceCIDRs: sources})
	}
	rules.Sort()
	return rules
}
