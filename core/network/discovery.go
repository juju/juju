// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package network

import (
	"context"
	"strings"

	"github.com/juju/juju/internal/errors"
)

// GetObservedNetworkConfig uses the given source to find all available network
// interfaces and their assigned addresses, and returns the result as
// []params.NetworkConfig. In addition to what the source returns, a few
// additional transformations are done:
//
//   - On any OS, the state (UP/DOWN) of each interface and the DeviceIndex field,
//     will be correctly populated. Loopback interfaces are also properly detected
//     and will have InterfaceType set as LoopbackInterface.
//   - On Linux only, the InterfaceType field will be reliably detected for a few
//     types: BondInterface, BridgeInterface, VLAN_8021QInterface.
//   - Also on Linux, for interfaces that are discovered to be ports on a bridge,
//     the ParentInterfaceName will be populated with the name of the bridge.
//   - ConfigType fields will be set to ConfigManual when no address is detected,
//     or ConfigStatic when it is.
//   - Cloud-local addresses on host-local bridges (the default LXD and Docker
//     bridges) have their scope set to ScopeMachineLocal, unless the bridge
//     carries the IPv4 default route.
//   - NICs that correspond to the internal port of an OVS-managed switch will
//     have their type forced to bridge and their virtual port type set to
//     OvsPort.
//   - Ubuntu Fan bridges, their child interfaces, and fan-scoped addresses are
//     ignored, as fan networking is not supported.
//   - TODO: IPv6 link-local addresses will be ignored and treated as empty ATM.
func GetObservedNetworkConfig(source ConfigSource) (InterfaceInfos, error) {
	logger.Tracef(context.TODO(), "discovering observed machine network config...")

	interfaces, err := source.Interfaces()
	if err != nil {
		return nil, errors.Errorf("detecting network interfaces: %w", err)
	}
	if len(interfaces) == 0 {
		logger.Tracef(context.TODO(), "no network interfaces")
		return nil, nil
	}

	knownOVSBridges, err := source.OvsManagedBridges()
	if err != nil {
		// NOTE(achilleasa): we will only get an error here if we do
		// locate the OVS cli tools and get an error executing them.
		return nil, errors.Errorf("querying OVS bridges: %w", err)
	}

	defaultRoute, defaultRouteDevice, err := source.DefaultRoute()
	if err != nil {
		return nil, errors.Errorf("retrieving default route: %w", err)
	}

	devicesByName := make(map[string]LinkLayerDeviceInfo, len(interfaces))
	var bridgeNames []string
	for _, nic := range interfaces {
		name, deviceType := nic.Name(), nic.Type()
		devicesByName[name] = LinkLayerDeviceInfo{Type: deviceType}
		if deviceType == BridgeDevice {
			bridgeNames = append(bridgeNames, name)
		}
	}
	updateParentsForBridgePorts(bridgeNames, devicesByName, source)

	var configs InterfaceInfos
	var noAddressesNics []string
	for _, nic := range interfaces {
		name := nic.Name()
		if IsFanDevice(name, devicesByName) {
			logger.Debugf(context.TODO(), "ignoring observed fan interface %q", name)
			continue
		}

		virtualPortType := NonVirtualPort
		if knownOVSBridges.Contains(name) {
			virtualPortType = OvsPort
		}

		nicConfig := createInterfaceInfo(nic, virtualPortType)
		nicConfig.ParentInterfaceName = devicesByName[name].ParentName

		if nicConfig.InterfaceName == defaultRouteDevice {
			nicConfig.IsDefaultGateway = true
			nicConfig.GatewayAddress = NewMachineAddress(defaultRoute.String()).AsProviderAddress()
		}

		nicAddrs, err := nic.Addresses()
		if err != nil {
			return nil, errors.Errorf("detecting addresses for %q: %w", name, err)
		}

		if len(nicAddrs) > 0 {
			nicConfig.Addresses, err = addressesToConfig(nicConfig, nicAddrs)
			if err != nil {
				return nil, errors.Capture(err)
			}

			// TODO (manadart 2021-05-07): This preserves prior behaviour,
			// but is incorrect for DHCP configured devices.
			// At present we do not store a config type against the device,
			// only the addresses (which incorrectly default to static too).
			// This could be corrected by interrogating the DHCP leases for
			// the device, should we ever need that detail.
			// At present we do not - we only use it to determine if an address
			// has a configuration method of "loopback".
			if len(nicConfig.Addresses) > 0 && nicConfig.InterfaceType != LoopbackDevice {
				nicConfig.ConfigType = ConfigStatic
			}
		}
		if len(nicConfig.Addresses) == 0 {
			noAddressesNics = append(noAddressesNics, name)
		}
		configs = append(configs, nicConfig)
	}
	if len(noAddressesNics) > 0 {
		logger.Debugf(context.TODO(), "no addresses observed on interfaces %q", strings.Join(noAddressesNics, ", "))
	}

	return configs, nil
}

func createInterfaceInfo(nic ConfigSourceNIC,
	virtualPortType VirtualPortType,
) InterfaceInfo {
	configType := ConfigManual
	if nic.Type() == LoopbackDevice {
		configType = ConfigLoopback
	}

	isUp := nic.IsUp()

	// TODO (dimitern): Add DNS servers and search domains.
	return InterfaceInfo{
		DeviceIndex:     nic.Index(),
		MACAddress:      nic.HardwareAddr().String(),
		ConfigType:      configType,
		MTU:             nic.MTU(),
		InterfaceName:   nic.Name(),
		InterfaceType:   nic.Type(),
		NoAutoStart:     !isUp,
		Disabled:        !isUp,
		VirtualPortType: virtualPortType,
		Origin:          OriginMachine,
	}
}

func addressesToConfig(nic InterfaceInfo, nicAddrs []ConfigSourceAddr) ([]ProviderAddress, error) {
	var res ProviderAddresses

	// Preserve existing discovery behaviour; this does not establish that the
	// address is statically configured (see TODO above).
	addrConfigType := ConfigStatic
	if nic.InterfaceType == LoopbackDevice {
		addrConfigType = ConfigLoopback
	}
	demoteCloudLocal := IsHostLocalBridge(nic.InterfaceName) && !nic.IsDefaultGateway

	for _, nicAddr := range nicAddrs {
		if nicAddr == nil {
			return nil, errors.Errorf("cannot parse nil address on interface %q", nic.InterfaceName)
		}

		ip := nicAddr.IP()

		// TODO (macgreagoir): Skip IPv6 link-local until we decide how to handle them.
		if ip.To4() == nil && ip.IsLinkLocalUnicast() {
			logger.Tracef(context.TODO(), "skipping observed IPv6 link-local address %q on %q", ip, nic.InterfaceName)
			continue
		}

		opts := []func(mutator AddressMutator){
			WithConfigType(addrConfigType),
			WithSecondary(nicAddr.IsSecondary()),
		}

		if ipNet := nicAddr.IPNet(); ipNet != nil && ipNet.Mask != nil {
			opts = append(opts, WithCIDR(NetworkCIDRFromIPAndMask(ip, ipNet.Mask)))
		}

		// Constructing a core Address like this first,
		// then converting, populates the scope and type.
		addr := NewMachineAddress(ip.String(), opts...)
		if addr.Scope == ScopeFanLocal {
			logger.Tracef(context.TODO(), "skipping observed fan address %q on %q", ip, nic.InterfaceName)
			continue
		}
		if demoteCloudLocal && addr.Scope == ScopeCloudLocal {
			addr.Scope = ScopeMachineLocal
		}
		res = append(res, addr.AsProviderAddress())
	}

	return res, nil
}

func updateParentsForBridgePorts(
	bridgeNames []string, devicesByName map[string]LinkLayerDeviceInfo, source ConfigSource,
) {
	for _, bridgeName := range bridgeNames {
		for _, portName := range source.GetBridgePorts(bridgeName) {
			if port, ok := devicesByName[portName]; ok {
				port.ParentName = bridgeName
				devicesByName[portName] = port
			}
		}
	}
}
