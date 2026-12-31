package tunnel

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

type Binding struct {
	Listener  *net.TCPListener
	Transport net.Conn
	Active    atomic.Int64
}

func (b *Binding) Close() {
	b.Listener.Close()
	b.Transport.Close()
}

type Registry interface {
	Authorized(port uint16, token string) bool
	Activate(port uint16, token string, conn net.Conn) (*Binding, error)
	Deactivate(port uint16, b *Binding)
}

func Serve(ctx context.Context, listener net.Listener, signer ssh.Signer, registry Registry) error {
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Bound unauthenticated handshakes independently of long-lived sessions.
	pending := make(chan struct{}, 64)
	for {
		raw, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case pending <- struct{}{}:
			wg.Go(func() {
				defer raw.Close()
				stop := context.AfterFunc(ctx, func() { raw.Close() })
				defer stop()
				acceptClient(ctx, raw, signer, registry, pending)
			})
		default:
			raw.Close()
		}
	}
}

func acceptClient(ctx context.Context, raw net.Conn, signer ssh.Signer, registry Registry, pending chan struct{}) {
	var port uint16
	var token string
	config := &ssh.ServerConfig{MaxAuthTries: 2, PasswordCallback: func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		p, err := strconv.ParseUint(meta.User(), 10, 16)
		if err != nil || !registry.Authorized(uint16(p), string(pass)) {
			return nil, errors.New("denied")
		}
		port, token = uint16(p), string(pass)
		return nil, nil
	}}
	config.AddHostKey(signer)
	raw.SetDeadline(time.Now().Add(handshakeTimeout))
	conn, channels, requests, err := ssh.NewServerConn(raw, config)
	<-pending
	if err != nil {
		return
	}
	defer conn.Close()
	go rejectChannels(channels)
	request, ok := <-requests
	if !ok || request.Type != startRequest || !request.WantReply {
		return
	}
	binding, err := registry.Activate(port, token, raw)
	if err != nil {
		request.Reply(false, []byte(err.Error()))
		return
	}
	defer registry.Deactivate(port, binding)
	if err := request.Reply(true, nil); err != nil {
		return
	}
	raw.SetDeadline(time.Now().Add(3 * pingInterval))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go binding.forward(ctx, conn)
	for r := range requests {
		if r.Type != heartbeat {
			r.Reply(false, nil)
			continue
		}
		raw.SetDeadline(time.Now().Add(3 * pingInterval))
		if err := r.Reply(true, nil); err != nil {
			return
		}
	}
}

func (b *Binding) forward(ctx context.Context, conn ssh.Conn) {
	defer conn.Close()
	for {
		tcp, err := b.Listener.AcceptTCP()
		if err != nil {
			return
		}
		if b.Active.Load() >= maxStreams {
			tcp.Close()
			continue
		}
		b.Active.Add(1)
		go func() {
			defer b.Active.Add(-1)
			channel, reqs, err := conn.OpenChannel(streamType, nil)
			if err != nil {
				tcp.Close()
				return
			}
			relay(ctx, tcp, channel, reqs)
		}()
	}
}
