package availabilityprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"net"
	"time"
)

func ping(ctx context.Context, host string) Result {
	r := Result{Status: "abnormal", Message: "Ping 无响应或超时"}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addresses) == 0 {
		return r
	}
	address := addresses[0]
	for _, a := range addresses {
		if a.IP.To4() != nil {
			address = a
			break
		}
	}
	network, bind, proto := "ip4:icmp", "0.0.0.0", 1
	var echoType icmp.Type = ipv4.ICMPTypeEcho
	var replyType icmp.Type = ipv4.ICMPTypeEchoReply
	if address.IP.To4() == nil {
		network, bind, proto = "ip6:ipv6-icmp", "::", 58
		echoType = ipv6.ICMPTypeEchoRequest
		replyType = ipv6.ICMPTypeEchoReply
	}
	conn, err := icmp.ListenPacket(network, bind)
	if err != nil {
		return Result{Status: "unknown", Message: "探测节点无法执行 ICMP，请检查网络权限"}
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		return Result{Status: "unknown", Message: "无法创建 ICMP 请求"}
	}
	id := int(nonce[0])<<8 | int(nonce[1])
	seq := int(nonce[2])<<8 | int(nonce[3])
	msg := icmp.Message{Type: echoType, Body: &icmp.Echo{ID: id, Seq: seq, Data: nonce}}
	packet, err := msg.Marshal(nil)
	if err != nil {
		return r
	}
	started := time.Now()
	if _, err := conn.WriteTo(packet, &net.IPAddr{IP: address.IP, Zone: address.Zone}); err != nil {
		return r
	}
	buf := make([]byte, 1500)
	for ctx.Err() == nil {
		n, peer, err := conn.ReadFrom(buf)
		if err != nil {
			return r
		}
		ip, ok := peer.(*net.IPAddr)
		if !ok || !ip.IP.Equal(address.IP) {
			continue
		}
		reply, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil || reply.Type != replyType {
			continue
		}
		echo, ok := reply.Body.(*icmp.Echo)
		if !ok || echo.ID != id || echo.Seq != seq || !bytes.Equal(echo.Data, nonce) {
			continue
		}
		ms := float64(time.Since(started).Microseconds()) / 1000
		return Result{Status: "normal", Latency: &ms, Message: "Ping 检查通过"}
	}
	return r
}
