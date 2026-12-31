// Package tunnel carries one TCP connection per SSH channel. The only service
// offered by this SSH transport is forwarding a preconfigured TCP port.
package tunnel

import (
	"context"
	"io"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	streamType       = "tcp@proxy.v2"
	startRequest     = "start@proxy.v2"
	heartbeat        = "ping@proxy.v2"
	handshakeTimeout = 10 * time.Second
	pingInterval     = 15 * time.Second
	maxStreams       = 128
)

// Preserve half-closes: a peer may wait for EOF before sending its response.
func relay(ctx context.Context, tcp *net.TCPConn, channel ssh.Channel, requests <-chan *ssh.Request) {
	defer tcp.Close()
	defer channel.Close()
	stop := context.AfterFunc(ctx, func() { tcp.Close() })
	defer stop()
	go ssh.DiscardRequests(requests)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := io.Copy(channel, tcp); err != nil {
			channel.Close()
			return
		}
		channel.CloseWrite()
	}()
	if _, err := io.Copy(tcp, channel); err != nil {
		tcp.Close()
	} else {
		tcp.CloseWrite()
	}
	<-done
}

func rejectChannels(channels <-chan ssh.NewChannel) {
	for ch := range channels {
		ch.Reject(ssh.Prohibited, "unsupported channel")
	}
}
