package main

import (
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// localNetworks gives the networks of the Wi-Fi and Ethernet adapters that are
// up. A VPN adapter is of another kind, so its network is not among them. A test
// puts its own in.
var localNetworks = func() (nets []netip.Prefix) {
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		for a := first; a != nil; a = a.Next {
			wired := a.IfType == windows.IF_TYPE_ETHERNET_CSMACD || a.IfType == windows.IF_TYPE_IEEE80211
			if !wired || a.OperStatus != windows.IfOperStatusUp {
				continue
			}
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				ip, ok := netip.AddrFromSlice(u.Address.IP())
				if !ok || ip.Unmap().IsLinkLocalUnicast() {
					continue
				}
				n, err := ip.Unmap().Prefix(int(u.OnLinkPrefixLength))
				if err == nil && n.Bits() < n.Addr().BitLen() { // one address alone is no network
					nets = append(nets, n)
				}
			}
		}
		return nets
	}
	return nil
}
