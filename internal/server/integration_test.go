package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/1141520944/proxy/v2/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

func openTest(t *testing.T, dir string) *Store {
	t.Helper()
	store, err := Open(dir, net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func listenTest(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func freePort(t *testing.T) uint16 {
	l := listenTest(t)
	l.Close()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func startServer(t *testing.T, s *Store) string {
	l := listenTest(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- tunnel.Serve(ctx, l, s.Signer, s) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return l.Addr().String()
}

func startClient(t *testing.T, c tunnel.Config) context.CancelFunc {
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return stop
}

func (s *Store) onlineAt(port uint16) bool {
	for _, row := range s.list() {
		if row.Port == port {
			return row.Online
		}
	}
	return false
}

func create(t *testing.T, s *Store, addr string, local uint16) tunnel.Config {
	t.Helper()
	port := freePort(t)
	if err := s.change("create", port, "服务", local); err != nil {
		t.Fatal(err)
	}
	c, _ := s.config(port, addr)
	return c
}

func serveEcho(t *testing.T, tag string) uint16 {
	l := listenTest(t)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(10 * time.Second))
				// Do not reply until the visitor has half-closed its connection.
				msg, err := io.ReadAll(c)
				if err != nil {
					return
				}
				io.WriteString(c, tag)
				c.Write(msg)
			}()
		}
	}()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

func roundTrip(port uint16, tag string, id int) error {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(8 * time.Second))
	msg := bytes.Repeat([]byte{byte(id), 0, 255, 1}, 64*1024)
	if _, err := c.Write(msg); err != nil {
		return err
	}
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		return err
	}
	reply, err := io.ReadAll(c)
	if err != nil {
		return err
	}
	if !bytes.Equal(reply, append([]byte(tag), msg...)) {
		return fmt.Errorf("stream %d: unexpected reply (%d bytes)", id, len(reply))
	}
	return nil
}

func TestConcurrentTunnels(t *testing.T) {
	s := openTest(t, t.TempDir())
	addr := startServer(t, s)
	a := create(t, s, addr, serveEcho(t, "a"))
	stop := startClient(t, a)
	waitFor(t, func() bool { return s.onlineAt(a.Port) })
	b := create(t, s, addr, serveEcho(t, "b"))
	startClient(t, b)
	waitFor(t, func() bool { return s.onlineAt(b.Port) })
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			port, tag := a.Port, "a"
			if i%2 == 1 {
				port, tag = b.Port, "b"
			}
			if err := roundTrip(port, tag, i); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	waitFor(t, func() bool {
		for _, r := range s.list() {
			if r.Active != 0 {
				return false
			}
		}
		return true
	})
	stop()
	waitFor(t, func() bool { return !s.onlineAt(a.Port) })
	if err := roundTrip(b.Port, "b", 42); err != nil {
		t.Error(err)
	}
}

func TestPauseResumeDelete(t *testing.T) {
	s := openTest(t, t.TempDir())
	addr := startServer(t, s)
	c := create(t, s, addr, serveEcho(t, "z"))
	startClient(t, c)
	waitFor(t, func() bool { return s.onlineAt(c.Port) })
	target := fmt.Sprintf("127.0.0.1:%d", c.Port)
	active, err := net.Dial("tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	waitFor(t, func() bool { return s.list()[0].Active == 1 })
	if err := s.change("pause", c.Port, "", 0); err != nil {
		t.Fatal(err)
	}
	active.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := active.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection survived pause")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if s.Authorized(c.Port, c.Token) {
		t.Fatal("paused credential accepted")
	}
	if err := s.change("resume", c.Port, "", 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return s.onlineAt(c.Port) })
	if err := roundTrip(c.Port, "z", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.change("delete", c.Port, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.change("create", c.Port, "新服务", c.LocalPort); err != nil {
		t.Fatal(err)
	}
	if s.Authorized(c.Port, c.Token) {
		t.Fatal("deleted credential accepted")
	}
}

func TestAuthenticationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir)
	addr := startServer(t, s)
	c := create(t, s, addr, 80)
	copy := openTest(t, dir)
	if got, ok := copy.config(c.Port, addr); !ok || c != got || copy.admin != s.admin {
		t.Fatal("lost persisted settings")
	}
	if err := s.change("create", c.Port, "duplicate", 80); err == nil {
		t.Fatal("duplicate port accepted")
	}
	for _, tc := range []struct {
		token  string
		signer ssh.Signer
	}{{"wrong", s.Signer}, {c.Token, openTest(t, t.TempDir()).Signer}} {
		conn, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{User: strconv.Itoa(int(c.Port)), Auth: []ssh.AuthMethod{ssh.Password(tc.token)}, HostKeyCallback: ssh.FixedHostKey(tc.signer.PublicKey()), Timeout: time.Second})
		if err == nil {
			conn.Close()
			t.Fatal("invalid handshake accepted")
		}
	}
	if s.onlineAt(c.Port) {
		t.Fatal("unexpected active tunnel")
	}
}

func TestConsole(t *testing.T) {
	s := openTest(t, t.TempDir())
	h := s.Handler("127.0.0.1:7000")
	do := func(path string, auth bool, form url.Values, origin string) *httptest.ResponseRecorder {
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth {
			r.SetBasicAuth("admin", s.admin)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	port := freePort(t)
	path := fmt.Sprintf("/download/%d?platform=", port)
	for _, p := range []string{"/", "/api/tunnels", path + "config"} {
		if w := do(p, false, nil, ""); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	form := url.Values{"action": {"create"}, "name": {"<script>alert(1)</script>"}, "port": {strconv.Itoa(int(port))}, "local": {"80"}}
	if w := do("/tunnels", true, form, "https://untrusted.example"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := do("/tunnels", true, form, ""); w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatal(w.Result())
	}
	config := do(path+"config", true, nil, "")
	var c tunnel.Config
	if err := json.Unmarshal(config.Body.Bytes(), &c); err != nil || !s.Authorized(port, c.Token) {
		t.Fatal(err)
	}
	for _, p := range []string{"/", "/api/tunnels"} {
		w := do(p, true, nil, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), c.Token) || strings.Contains(w.Body.String(), "<script>alert(1)") {
			t.Fatalf("bad response: %s", p)
		}
	}
	for _, p := range available() {
		w := do(path+p.ID, true, nil, "")
		archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		file, err := archive.Open("client.json")
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(file)
		file.Close()
		if err != nil || !bytes.Equal(got, config.Body.Bytes()) {
			t.Fatal("mismatched archive configuration")
		}
	}
}
