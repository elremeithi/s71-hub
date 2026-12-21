//go:build windows

package node

import (
	"fmt"
	"net"
)

func listenUDPReuse(port int) (net.PacketConn, error) {
	return net.ListenPacket("udp4", fmt.Sprintf(":%d", port))
}
