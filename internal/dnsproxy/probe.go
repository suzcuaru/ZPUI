//go:build windows

package dnsproxy

import (
	"encoding/binary"
	"math/rand"
	"strings"
)

// buildProbeQuery — минимальный A-запрос для проб живости (по образцу
// xboxdns.dnsProbe: не зависит от системного резолвера, который настраиваем).
func buildProbeQuery() []byte {
	id := uint16(rand.Intn(1 << 16))
	head := make([]byte, 12)
	binary.BigEndian.PutUint16(head[0:], id)
	binary.BigEndian.PutUint16(head[2:], 0x0100) // recursion desired
	binary.BigEndian.PutUint16(head[4:], 1)      // QDCOUNT
	buf := append([]byte{}, head...)
	for _, label := range strings.Split("zpui.probe.internal", ".") {
		buf = append(buf, byte(len(label)))
		buf = append(buf, label...)
	}
	buf = append(buf, 0)
	tail := make([]byte, 4)
	binary.BigEndian.PutUint16(tail[0:], 1) // QTYPE=A
	binary.BigEndian.PutUint16(tail[2:], 1) // QCLASS=IN
	return append(buf, tail...)
}
