// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package network

import (
	"net/netip"
	"runtime"
	"strings"
)

// LinkLayerDeviceType defines the type of a link-layer network device.
type LinkLayerDeviceType string

const (
	// UnknownDevice indicates that the type of this device is not known.
	UnknownDevice LinkLayerDeviceType = ""

	// LoopbackDevice is used for loopback devices.
	LoopbackDevice LinkLayerDeviceType = "loopback"

	// EthernetDevice is used for Ethernet (IEEE 802.3) devices.
	EthernetDevice LinkLayerDeviceType = "ethernet"

	// VLAN8021QDevice is used for IEEE 802.1Q VLAN devices.
	VLAN8021QDevice LinkLayerDeviceType = "802.1q"

	// BondDevice is used for bonding devices.
	BondDevice LinkLayerDeviceType = "bond"

	// BridgeDevice is used for OSI layer-2 bridge devices.
	BridgeDevice LinkLayerDeviceType = "bridge"

	// VXLANDevice is used for Virtual Extensible LAN devices.
	VXLANDevice LinkLayerDeviceType = "vxlan"

	// VirtualEthernetDevice is used for virtual Ethernet devices.
	VirtualEthernetDevice LinkLayerDeviceType = "veth"
)

const (
	// DefaultLXDBridge is the bridge that gets used for LXD containers.
	DefaultLXDBridge = "lxdbr0"

	// DefaultDockerBridge is the bridge that is set up by Docker.
	DefaultDockerBridge = "docker0"

	// FanBridgePrefix is the device name prefix used by Ubuntu Fan bridges.
	FanBridgePrefix = "fan-"
)

func (t LinkLayerDeviceType) String() string {
	return string(t)
}

// IsHostLocalBridge returns true if the input device name is that of a bridge
// that exists only to connect workloads local to the host, such as the default
// LXD and Docker bridges. Addresses on these bridges are not reachable from
// outside the host by default.
func IsHostLocalBridge(name string) bool {
	switch name {
	case DefaultLXDBridge, DefaultDockerBridge:
		return true
	}
	return false
}

// LinkLayerDeviceInfo describes a named device's type and parent.
type LinkLayerDeviceInfo struct {
	Type       LinkLayerDeviceType
	ParentName string
}

// IsFanDevice returns true if name is an Ubuntu Fan bridge or descends from
// one, using the type and parent of each device in devicesByName.
// If the bridge type is unavailable, only its name is checked.
func IsFanDevice(name string, devicesByName map[string]LinkLayerDeviceInfo) bool {
	if len(devicesByName) == 0 {
		return false
	}
	for range len(devicesByName) + 1 {
		device := devicesByName[name]
		if (device.Type == BridgeDevice || device.Type == UnknownDevice) && IsFanBridge(name) {
			return true
		}
		if device.ParentName == "" {
			return false
		}
		name = device.ParentName
	}
	return false
}

// IsFanBridge reports whether name follows the default Ubuntu Fan bridge
// naming scheme, such as "fan-252" or the sliced-mode "fan-252-3-4".
// fanctl supports --bridge=<custom name>, which is not supported here.
func IsFanBridge(name string) bool {
	if name == "" {
		return false
	}
	suffix, ok := strings.CutPrefix(name, FanBridgePrefix)
	if !ok || strings.HasSuffix(suffix, "-0") {
		return false
	}
	// fanctl joins the IPv4 octets with hyphens and drops trailing zeroes.
	missingOctets := 3 - strings.Count(suffix, "-")
	if missingOctets < 0 {
		return false
	}
	ip, err := netip.ParseAddr(strings.ReplaceAll(suffix, "-", ".") + strings.Repeat(".0", missingOctets))
	return err == nil && ip.Is4()
}

// IsValidLinkLayerDeviceType returns whether the given value is a valid
// link-layer network device type.
func IsValidLinkLayerDeviceType(value string) bool {
	switch LinkLayerDeviceType(value) {
	case LoopbackDevice, EthernetDevice, VLAN8021QDevice, BondDevice, BridgeDevice, VXLANDevice, VirtualEthernetDevice:
		return true
	}
	return false
}

// IsValidLinkLayerDeviceName returns whether the given name is a valid network
// link-layer device name, depending on the runtime.GOOS value.
func IsValidLinkLayerDeviceName(name string) bool {
	return isValidLinkLayerDeviceName(name, runtime.GOOS)
}

func isValidLinkLayerDeviceName(name string, runtimeOS string) bool {
	if runtimeOS == "linux" {
		return isValidLinuxDeviceName(name)
	}
	hasHash := strings.Contains(name, "#")
	return !hasHash && stringLengthBetween(name, 1, 255)
}

// isValidLinuxDeviceName returns whether the given deviceName is valid,
// using the same criteria as dev_valid_name(9) in the Linux kernel:
// - no whitespace allowed
// - length from 1 to 15 ASCII characters
// - literal "." and ".." as names are not allowed.
// Additionally, we don't allow "#" in the name.
func isValidLinuxDeviceName(name string) bool {
	hasWhitespace := whitespaceReplacer.Replace(name) != name
	isDot, isDoubleDot := name == ".", name == ".."
	hasValidLength := stringLengthBetween(name, 1, 15)
	hasHash := strings.Contains(name, "#")

	return hasValidLength && !(hasHash || hasWhitespace || isDot || isDoubleDot)
}

// whitespaceReplacer strips whitespace characters from the input string.
var whitespaceReplacer = strings.NewReplacer(
	" ", "",
	"\t", "",
	"\v", "",
	"\n", "",
	"\r", "",
)

func stringLengthBetween(value string, minLength, maxLength uint) bool {
	length := uint(len(value))
	return length >= minLength && length <= maxLength
}

// PlaceholderDeviceName is the device name used for placeholder link-layer
// devices created for k8s cloud containers and services. These are not real
// network interfaces and must never carry a descriptive name that could leak
// via network-get.
const PlaceholderDeviceName = ""
