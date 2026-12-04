// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package acl_test

import (
	"testing"

	"github.com/canonical/lxd/shared/api"
	"github.com/juju/tc"

	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/network/firewall"
	"github.com/juju/juju/internal/provider/lxd/acl"
	coretesting "github.com/juju/juju/internal/testing"
)

type ingressSuite struct {
	coretesting.BaseSuite
}

func TestIngressSuite(t *testing.T) {
	tc.Run(t, &ingressSuite{})
}

func (*ingressSuite) TestEncodeAndDecode(c *tc.C) {
	dns := network.MustParsePortRange("53/udp")
	https := network.MustParsePortRange("443/tcp")
	tcpRange := network.MustParsePortRange("8000-8010/tcp")
	icmp := network.MustParsePortRange("icmp")
	input := firewall.IngressRules{
		firewall.NewIngressRule(dns, "2001:db8::1/128"),
		firewall.NewIngressRule(tcpRange, "192.0.2.0/24"),
		firewall.NewIngressRule(icmp),
		firewall.NewIngressRule(https, "198.51.100.1/32"),
		firewall.NewIngressRule(network.PortRange{Protocol: "TCP", FromPort: 8000, ToPort: 8010},
			"192.0.2.42/24", "2001:db8:0:1::/64"),
	}

	entries, err := acl.EncodeIngressRules(input)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.DeepEquals, []api.NetworkACLRule{
		allow("icmp4", "", "0.0.0.0/0"),
		allow("icmp6", "", "::/0"),
		allow("tcp", "443", "198.51.100.1/32"),
		allow("tcp", "8000-8010", "192.0.2.0/24"),
		allow("tcp", "8000-8010", "2001:db8:0:1::/64"),
		allow("udp", "53", "2001:db8::1/128"),
	})
	got, err := acl.DecodeIngressRules(entries)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, firewall.IngressRules{
		firewall.NewIngressRule(icmp, "0.0.0.0/0", "::/0"),
		firewall.NewIngressRule(https, "198.51.100.1/32"),
		firewall.NewIngressRule(tcpRange, "192.0.2.0/24", "2001:db8:0:1::/64"),
		firewall.NewIngressRule(dns, "2001:db8::1/128"),
	})
}

func (*ingressSuite) TestDecodeNativeListsAndEncode(c *tc.C) {
	logged := allow("udp", "5353, 53-54", "2001:db8::1, 192.0.2.2/24")
	logged.State = "logged"
	logged.Description = "Allow and log DNS"
	disabled := allow("tcp", "22", "")
	disabled.State = "disabled"

	got, err := acl.DecodeIngressRules([]api.NetworkACLRule{
		logged, disabled, allow("udp", "53-54", "192.0.2.0/24, 198.51.100.9"),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("53-54/udp"),
			"192.0.2.0/24", "198.51.100.9/32", "2001:db8::1/128"),
		firewall.NewIngressRule(network.MustParsePortRange("5353/udp"),
			"192.0.2.0/24", "2001:db8::1/128"),
	})
	entries, err := acl.EncodeIngressRules(got)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.DeepEquals, []api.NetworkACLRule{
		allow("udp", "53-54", "192.0.2.0/24"),
		allow("udp", "53-54", "198.51.100.9/32"),
		allow("udp", "53-54", "2001:db8::1/128"),
		allow("udp", "5353", "192.0.2.0/24"),
		allow("udp", "5353", "2001:db8::1/128"),
	})
}

func (*ingressSuite) TestUnrestrictedSourcesAndPorts(c *tc.C) {
	for _, protocol := range []string{"tcp", "udp"} {
		portRange := network.PortRange{Protocol: protocol, FromPort: 0, ToPort: 65535}
		got, err := acl.DecodeIngressRules([]api.NetworkACLRule{allow(protocol, "", "")})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, firewall.IngressRules{
			firewall.NewIngressRule(portRange, "0.0.0.0/0", "::/0"),
		})
		entries, err := acl.EncodeIngressRules(firewall.IngressRules{firewall.NewIngressRule(portRange)})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.DeepEquals, []api.NetworkACLRule{
			allow(protocol, "0-65535", "0.0.0.0/0"),
			allow(protocol, "0-65535", "::/0"),
		})
	}
}

func (*ingressSuite) TestICMPAddressFamily(c *tc.C) {
	icmp := network.MustParsePortRange("icmp")
	for _, test := range []struct {
		protocol, source, cidr string
	}{
		{"icmp4", "", "0.0.0.0/0"},
		{"icmp6", "", "::/0"},
		{"icmp4", "198.51.100.42", "198.51.100.42/32"},
		{"icmp6", "2001:db8::42/64", "2001:db8::/64"},
		{"icmp4", "::ffff:192.0.2.1/120", "192.0.2.0/24"},
	} {
		got, err := acl.DecodeIngressRules([]api.NetworkACLRule{allow(test.protocol, "", test.source)})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, firewall.IngressRules{firewall.NewIngressRule(icmp, test.cidr)})
		entries, err := acl.EncodeIngressRules(got)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.DeepEquals, []api.NetworkACLRule{allow(test.protocol, "", test.cidr)})
	}
}

func (*ingressSuite) TestEmpty(c *tc.C) {
	entries, err := acl.EncodeIngressRules(nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.HasLen, 0)
	rules, err := acl.DecodeIngressRules(nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rules, tc.HasLen, 0)
}

func (*ingressSuite) TestInvalidJujuRules(c *tc.C) {
	valid := firewall.NewIngressRule(network.MustParsePortRange("80/tcp"))
	for _, rule := range []firewall.IngressRule{
		firewall.NewIngressRule(valid.PortRange, "192.0.2.1"),
		firewall.NewIngressRule(network.PortRange{Protocol: "sctp"}),
		firewall.NewIngressRule(network.PortRange{Protocol: "icmp", FromPort: 8, ToPort: 8}),
		firewall.NewIngressRule(network.PortRange{Protocol: "tcp", FromPort: 443, ToPort: 80}),
	} {
		entries, err := acl.EncodeIngressRules(firewall.IngressRules{valid, rule})
		c.Check(err, tc.NotNil, tc.Commentf("rule %+v", rule))
		c.Check(entries, tc.HasLen, 0)
	}
}

func (*ingressSuite) TestUnsupportedLXDEntries(c *tc.C) {
	valid := allow("tcp", "443", "")
	for _, entry := range []api.NetworkACLRule{
		{State: "invalid", Action: "allow", Protocol: "tcp"},
		{State: "enabled", Action: "drop", Protocol: "tcp"},
		{State: "enabled", Action: "allow", Protocol: "tcp", SourcePort: "53"},
		{State: "enabled", Action: "allow", Protocol: "tcp", Destination: "192.0.2.1"},
		{State: "enabled", Action: "allow", Protocol: "icmp4", ICMPType: "3"},
		{State: "enabled", Action: "allow", Protocol: "icmp6", ICMPCode: "1"},
		allow("", "", ""),
		allow("sctp", "80", ""),
		allow("icmp4", "80", ""),
		allow("icmp4", "", "192.0.2.1, 2001:db8::/64"),
		allow("icmp6", "", "192.0.2.1"),
		allow("tcp", "80,65536", ""),
		allow("tcp", "icmp", ""),
		allow("udp", "80-79", ""),
		allow("tcp", "80", "192.0.2.1, @external"),
		allow("tcp", "80", "192.0.2.1-192.0.2.5"),
	} {
		rules, err := acl.DecodeIngressRules([]api.NetworkACLRule{valid, entry})
		c.Check(err, tc.ErrorMatches, "ingress entry 1: .*", tc.Commentf("entry %+v", entry))
		c.Check(rules, tc.HasLen, 0)
	}
}

func allow(protocol, destinationPort, source string) api.NetworkACLRule {
	return api.NetworkACLRule{
		State: "enabled", Action: "allow", Protocol: protocol,
		DestinationPort: destinationPort, Source: source,
	}
}
