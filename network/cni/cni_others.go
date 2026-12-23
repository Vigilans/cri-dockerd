//go:build !windows
// +build !windows

/*
Copyright 2021 Mirantis

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cni

import (
	"fmt"
	"net"

	"github.com/Mirantis/cri-dockerd/config"

	"github.com/containernetworking/cni/libcni"
	types100 "github.com/containernetworking/cni/pkg/types/100"
	runtimeapi "k8s.io/cri-api/pkg/apis/runtime/v1"

	"github.com/Mirantis/cri-dockerd/network"
)

func getLoNetwork(binDirs []string) *cniNetwork {
	loConfig, err := libcni.ConfListFromBytes([]byte(`{
  "cniVersion": "0.2.0",
  "name": "cni-loopback",
  "plugins":[{
    "type": "loopback"
  }]
}`))
	if err != nil {
		// The hardcoded config above should always be valid and unit tests will
		// catch this
		panic(err)
	}
	loNetwork := &cniNetwork{
		name:          "lo",
		NetworkConfig: loConfig,
		CNIConfig:     &libcni.CNIConfig{Path: binDirs},
	}

	return loNetwork
}

func (plugin *cniNetworkPlugin) platformInit() error {
	var err error
	plugin.nsenterPath, err = plugin.execer.LookPath("nsenter")
	if err != nil {
		return err
	}
	return nil
}

// Also fix the runtime's call to Status function to be done only in the case that the IP is lost, no need to do periodic calls
func (plugin *cniNetworkPlugin) GetPodNetworkStatus(
	namespace string,
	name string,
	id config.ContainerID,
) (*network.PodNetworkStatus, error) {
	netnsPath, err := plugin.host.GetNetNS(id.ID)
	if err != nil {
		return nil, fmt.Errorf("CNI failed to retrieve network namespace path: %v", err)
	}
	if netnsPath == "" {
		return nil, fmt.Errorf(
			"cannot find the network namespace, skipping pod network status for container %q",
			id,
		)
	}

	ips, err := network.GetPodIPs(
		plugin.execer,
		plugin.nsenterPath,
		netnsPath,
		network.DefaultInterfaceName,
	)
	if err != nil || len(ips) == 0 {
		// Sandboxed runtimes like gVisor move the eth0 address out of the host
		// network namespace into their userspace netstack; fall back to the
		// cached CNI ADD result recorded by libcni.
		if cachedIPs, cacheErr := plugin.getPodIPsFromCache(id, netnsPath); cacheErr == nil && len(cachedIPs) > 0 {
			ips = cachedIPs
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}

	if len(ips) == 0 {
		return nil, fmt.Errorf(
			"cannot find pod IPs in the network namespace, skipping pod network status for container %q",
			id,
		)
	}

	return &network.PodNetworkStatus{
		IP:  ips[0],
		IPs: ips,
	}, nil
}

func (plugin *cniNetworkPlugin) getPodIPsFromCache(
	id config.ContainerID,
	netnsPath string,
) ([]net.IP, error) {
	defaultNet := plugin.getDefaultNetwork()
	if defaultNet == nil || defaultNet.CNIConfig == nil || defaultNet.NetworkConfig == nil {
		return nil, fmt.Errorf("default CNI network is not initialized")
	}

	rt := &libcni.RuntimeConf{
		ContainerID: id.ID,
		NetNS:       netnsPath,
		IfName:      network.DefaultInterfaceName,
		CacheDir:    plugin.cacheDir,
	}
	res, err := defaultNet.CNIConfig.GetNetworkListCachedResult(defaultNet.NetworkConfig, rt)
	if err != nil || res == nil {
		return nil, err
	}

	result, err := types100.GetResult(res)
	if err != nil {
		return nil, err
	}

	var ipv4s, ipv6s []net.IP
	for _, ipc := range result.IPs {
		if ipc == nil || len(ipc.Address.IP) == 0 {
			continue
		}
		if ipc.Address.IP.To4() != nil {
			ipv4s = append(ipv4s, ipc.Address.IP)
		} else {
			ipv6s = append(ipv6s, ipc.Address.IP)
		}
	}
	return append(ipv4s, ipv6s...), nil
}

// buildDNSCapabilities builds cniDNSConfig from runtimeapi.DNSConfig.
func buildDNSCapabilities(dnsConfig *runtimeapi.DNSConfig) *cniDNSConfig {
	return nil
}
