// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package network

import (
	"strings"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/internal/testhelpers"
)

type linkLayerSuite struct {
	testhelpers.IsolationSuite
}

func TestLinkLayerSuite(t *testing.T) {
	tc.Run(t, &linkLayerSuite{})
}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceTypeValid(c *tc.C) {
	validTypes := []LinkLayerDeviceType{
		LoopbackDevice,
		EthernetDevice,
		VLAN8021QDevice,
		BondDevice,
		BridgeDevice,
		VXLANDevice,
		VirtualEthernetDevice,
	}

	for _, value := range validTypes {
		result := IsValidLinkLayerDeviceType(string(value))
		c.Check(result, tc.IsTrue)
	}
}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceTypeInvalid(c *tc.C) {
	result := IsValidLinkLayerDeviceType("")
	c.Check(result, tc.IsFalse)

	result = IsValidLinkLayerDeviceType("anything")
	c.Check(result, tc.IsFalse)

	result = IsValidLinkLayerDeviceType(" ")
	c.Check(result, tc.IsFalse)

	result = IsValidLinkLayerDeviceType("unknown")
	c.Check(result, tc.IsFalse)
}

func (s *linkLayerSuite) TestIsHostLocalBridge(c *tc.C) {
	// Literals are used rather than the constants, so that a change to
	// either constant is caught here.
	c.Check(IsHostLocalBridge("lxdbr0"), tc.IsTrue)
	c.Check(IsHostLocalBridge("docker0"), tc.IsTrue)

	for _, name := range []string{
		// Empty or whitespace only.
		"",
		" ",
		// Other devices.
		"eth0",
		"br-eth0",
		"virbr0",
		// Prefix and suffix near-misses.
		"lxdbr",
		"lxdbr1",
		"docker",
		"docker1",
		"lxdbr0docker0",
		// VLAN and alias forms.
		"lxdbr0.100",
		"lxdbr0:1",
		"docker0.10",
		// Device names are case-sensitive.
		"LXDBR0",
		"Docker0",
		// Surrounding whitespace.
		" lxdbr0",
		"lxdbr0 ",
		"lxdbr0\n",
		"\tdocker0",
		// Combined or NUL-terminated.
		"lxdbr0,docker0",
		"lxdbr0\x00",
	} {
		c.Check(IsHostLocalBridge(name), tc.IsFalse, tc.Commentf("name %q", name))
	}
}

func (s *linkLayerSuite) TestIsFanBridge(c *tc.C) {
	for _, name := range []string{"fan-252", "fan-250", "fan-1", "fan-252-3-4"} {
		c.Check(IsFanBridge(name), tc.IsTrue, tc.Commentf("name %q", name))
	}

	for _, name := range []string{
		"",
		"fan",
		"fan-",
		"fan0",
		"fan-backup",
		"fan-uplink",
		"fan-256",
		"fan-252-backup",
		"fan-252-03-4",
		"fan-252-3-0",
		"fan-252-1-2-3-4",
		"ftun0",
		"eth0",
		"br-eth0",
		"lxdbr0",
		"docker0",
		"FAN-252",
		" fan-252",
		"my-fan-252",
	} {
		c.Check(IsFanBridge(name), tc.IsFalse, tc.Commentf("name %q", name))
	}
}

func (s *linkLayerSuite) TestIsFanDevice(c *tc.C) {
	devices := map[string]LinkLayerDeviceInfo{
		"fan-252":    {Type: BridgeDevice},
		"fan-251":    {},
		"ftun0":      {Type: VXLANDevice, ParentName: "fan-252"},
		"veth0":      {Type: VirtualEthernetDevice, ParentName: "ftun0"},
		"fan-250":    {Type: EthernetDevice},
		"eth0":       {Type: EthernetDevice, ParentName: "br-eth0"},
		"br-eth0":    {Type: BridgeDevice},
		"fan-backup": {Type: BridgeDevice},
		"eth1":       {Type: EthernetDevice, ParentName: "fan-backup"},
		"cycleA":     {ParentName: "cycleB"},
		"cycleB":     {ParentName: "cycleA"},
	}

	c.Check(IsFanDevice("fan-252", devices), tc.IsTrue)
	c.Check(IsFanDevice("fan-251", devices), tc.IsTrue)
	c.Check(IsFanDevice("ftun0", devices), tc.IsTrue)
	c.Check(IsFanDevice("veth0", devices), tc.IsTrue)

	c.Check(IsFanDevice("fan-252", nil), tc.IsFalse)
	c.Check(IsFanDevice("eth0", nil), tc.IsFalse)
	c.Check(IsFanDevice("eth0", devices), tc.IsFalse)
	c.Check(IsFanDevice("br-eth0", devices), tc.IsFalse)
	c.Check(IsFanDevice("fan-250", devices), tc.IsFalse)
	c.Check(IsFanDevice("fan-backup", devices), tc.IsFalse)
	c.Check(IsFanDevice("eth1", devices), tc.IsFalse)
	c.Check(IsFanDevice("cycleA", devices), tc.IsFalse)
}

var validUnixDeviceNames = []string{"eth0", "eno1", "br-eth0.123", "tun:1", "bond0.42"}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceNameValidNamesLinux(c *tc.C) {
	for i, name := range validUnixDeviceNames {
		c.Logf("test #%d: %q -> valid", i, name)
		result := isValidLinkLayerDeviceName(name, "linux")
		c.Check(result, tc.IsTrue)
	}
}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceNameInvalidNamesLinux(c *tc.C) {
	for i, name := range []string{
		"",
		strings.Repeat("x", 16),
		"with-hash#",
		"has spaces",
		"has\tabs",
		"has\newline",
		"has\r",
		"has\vtab",
		".",
		"..",
	} {
		c.Logf("test #%d: %q -> invalid", i, name)
		result := isValidLinkLayerDeviceName(name, "linux")
		c.Check(result, tc.IsFalse)
	}
}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceNameValidNamesNonLinux(c *tc.C) {
	validDeviceNames := append(validUnixDeviceNames,
		// Windows network device as friendly name and as underlying UUID.
		"Local Area Connection", "{4a62b748-43d0-4136-92e4-22ce7ee31938}",
	)

	for i, name := range validDeviceNames {
		c.Logf("test #%d: %q -> valid", i, name)
		result := isValidLinkLayerDeviceName(name, "non-linux")
		c.Check(result, tc.IsTrue)
	}
}

func (s *linkLayerSuite) TestIsValidLinkLayerDeviceNameInvalidNamesNonLinux(c *tc.C) {
	os := "non-linux"

	result := isValidLinkLayerDeviceName("", os)
	c.Check(result, tc.IsFalse)

	const wayTooLongLength = 1024
	result = isValidLinkLayerDeviceName(strings.Repeat("x", wayTooLongLength), os)
	c.Check(result, tc.IsFalse)

	result = isValidLinkLayerDeviceName("hash# not allowed", os)
	c.Check(result, tc.IsFalse)
}

func (s *linkLayerSuite) TestStringLengthBetweenWhenTooShort(c *tc.C) {
	result := stringLengthBetween("", 1, 2)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("", 1, 1)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("1", 2, 3)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("12", 3, 3)
	c.Check(result, tc.IsFalse)
}

func (s *linkLayerSuite) TestStringLengthBetweenWhenTooLong(c *tc.C) {
	result := stringLengthBetween("1", 0, 0)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("12", 1, 1)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("123", 1, 2)
	c.Check(result, tc.IsFalse)

	result = stringLengthBetween("123", 0, 1)
	c.Check(result, tc.IsFalse)
}

func (s *linkLayerSuite) TestStringLengthBetweenWhenWithinLimit(c *tc.C) {
	const (
		minLength = 1
		maxLength = 255
	)
	for i := minLength; i <= maxLength; i++ {
		input := strings.Repeat("x", i)
		result := stringLengthBetween(input, minLength, maxLength)
		c.Check(result, tc.IsTrue)
	}
}
