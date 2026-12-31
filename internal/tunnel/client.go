package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
)

type Config struct {
	Server    string `json:"server"`
	HostKey   string `json:"host_key"`
	Port      uint16 `json:"public_port"`
	LocalPort uint16 `json:"local_port"`
	Token     string `json:"token"`
}

func (c Config) Run(ctx context.Context) error {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
	if err != nil {
		return fmt.Errorf("服务器公钥无效: %w", err)
	}
	host, port, err := net.SplitHostPort(c.Server)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || e != nil || n == 0 || c.Port == 0 || c.LocalPort == 0 || c.Token == "" {
		return errors.New("请检查 client.json 中的服务器地址、端口和凭据")
	}
	auth := &ssh.ClientConfig{
		User:            strconv.Itoa(int(c.Port)),
		Auth:            []ssh.AuthMethod{ssh.Password(c.Token)},
		HostKeyCallback: ssh.FixedHostKey(key),
	}
	delay := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := c.connect(ctx, auth)
		if ctx.Err() != nil {
			break
		}
		if time.Since(started) > time.Minute {
			delay = time.Second
		}
		log.Printf("隧道断开 (%v)，%s 后重连", err, delay)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
	}
	return nil
}

func (c Config) connect(parent context.Context, auth *ssh.ClientConfig) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	dialer := net.Dialer{Timeout: handshakeTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", c.Server)
	if err != nil {
		return err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	raw.SetDeadline(time.Now().Add(handshakeTimeout))
	conn, channels, requests, err := ssh.NewClientConn(raw, c.Server, auth)
	if err != nil {
		return err
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	ok, msg, err := conn.SendRequest(startRequest, true, nil)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("服务器未开启映射: %s", msg)
	}
	raw.SetDeadline(time.Now().Add(3 * pingInterval))
	go keepAlive(ctx, raw, conn)
	local := fmt.Sprintf("127.0.0.1:%d", c.LocalPort)
	log.Printf("已连接 %s，映射端口 %d → %s，按 Ctrl+C 断开", c.Server, c.Port, local)
	slots := make(chan struct{}, maxStreams)
	for ch := range channels {
		if ch.ChannelType() != streamType {
			ch.Reject(ssh.Prohibited, "unsupported channel")
			continue
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				d := net.Dialer{Timeout: 5 * time.Second}
				tcp, err := d.DialContext(ctx, "tcp", local)
				if err != nil {
					log.Printf("本地服务不可用: %v", err)
					ch.Reject(ssh.ConnectionFailed, "local service unavailable")
					return
				}
				stream, reqs, err := ch.Accept()
				if err != nil {
					tcp.Close()
					return
				}
				relay(ctx, tcp.(*net.TCPConn), stream, reqs)
			}()
		default:
			ch.Reject(ssh.ResourceShortage, "busy")
		}
	}
	return conn.Wait()
}

func keepAlive(ctx context.Context, raw net.Conn, conn ssh.Conn) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ok, _, err := conn.SendRequest(heartbeat, true, nil); err != nil || !ok {
				raw.Close()
				return
			}
			raw.SetDeadline(time.Now().Add(3 * pingInterval))
		}
	}
}
