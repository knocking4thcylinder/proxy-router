package netif

import (
	"cmp"
	"net"
	"slices"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Windows chooses the longest prefix, then route metric plus interface metric.
func familyRoutes(family string) ([]Route, error) {
	af := winipcfg.AddressFamily(windows.AF_INET)
	if family == "inet6" {
		af = windows.AF_INET6
	}
	table, err := winipcfg.GetIPForwardTable2(af)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		route Route
		bits  int
		cost  uint64
	}
	var candidates []candidate
	for _, row := range table {
		bits := row.DestinationPrefix.Prefix().Bits()
		if bits < 0 || bits > 1 || row.Loopback {
			continue
		}
		link, err := net.InterfaceByIndex(int(row.InterfaceIndex))
		if err != nil || link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		ip, err := row.InterfaceLUID.IPInterface(af)
		if err != nil || !ip.Connected {
			continue
		}
		via := row.NextHop.Addr()
		candidates = append(candidates, candidate{Route{Iface: link.Name, Gateway: via.IsValid() && !via.IsUnspecified(), Addr: via.String()}, bits, uint64(row.Metric) + uint64(ip.Metric)})
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return cmp.Or(cmp.Compare(b.bits, a.bits), cmp.Compare(a.cost, b.cost)) })
	var result []Route
	for _, c := range candidates {
		result = append(result, c.route)
	}
	return result, nil
}
