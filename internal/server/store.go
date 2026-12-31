package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/1141520944/proxy/v2/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

type rule struct {
	Name      string `json:"name"`
	Port      uint16 `json:"public_port"`
	LocalPort uint16 `json:"local_port"`
	Token     string `json:"token"`
	Paused    bool   `json:"paused"`
}

func (r rule) valid() bool {
	return strings.TrimSpace(r.Name) != "" && utf8.RuneCountInString(r.Name) <= 64 && r.Port >= 1024 && r.LocalPort != 0 && len(r.Token) >= 20
}

type Store struct {
	mu       sync.Mutex
	file     string
	bind     net.IP
	rules    map[uint16]rule
	online   map[uint16]*tunnel.Binding
	failures map[uint16]string
	Signer   ssh.Signer
	admin    string
}

func Open(dir string, bind net.IP) (*Store, error) {
	if bind == nil {
		return nil, errors.New("映射监听地址必须是 IP")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	admin, err := secretFile(filepath.Join(dir, "admin.txt"), func() []byte { return []byte(rand.Text() + "\n") })
	if err != nil {
		return nil, err
	}
	seed, err := secretFile(filepath.Join(dir, "host.key"), func() []byte {
		b := make([]byte, ed25519.SeedSize)
		rand.Read(b)
		return b
	})
	if err != nil {
		return nil, err
	}
	password := strings.TrimSpace(string(admin))
	if len(password) < 20 || len(seed) != ed25519.SeedSize {
		return nil, errors.New("请检查 admin.txt 和 host.key 的内容")
	}
	signer, err := ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
	if err != nil {
		return nil, err
	}
	s := &Store{
		file:     filepath.Join(dir, "rules.json"),
		bind:     bind,
		admin:    password,
		Signer:   signer,
		rules:    make(map[uint16]rule),
		online:   make(map[uint16]*tunnel.Binding),
		failures: make(map[uint16]string),
	}
	data, err := os.ReadFile(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.rules); err != nil {
		return nil, err
	}
	if s.rules == nil {
		return nil, errors.New("无效的 rules.json")
	}
	for p, r := range s.rules {
		if r.Port != p || !r.valid() {
			return nil, fmt.Errorf("无效的映射 %d", p)
		}
	}
	return s, nil
}

func secretFile(path string, generate func() []byte) ([]byte, error) {
	data, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	data = generate()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return nil, err
	}
	return data, f.Close()
}

func (s *Store) save() error {
	f, err := os.CreateTemp(filepath.Dir(s.file), "rules-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(s.rules); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.file)
}

func (s *Store) listen(port uint16) (*net.TCPListener, error) {
	network := "tcp6"
	if s.bind.To4() != nil {
		network = "tcp4"
	}
	return net.ListenTCP(network, &net.TCPAddr{IP: s.bind, Port: int(port)})
}

func (s *Store) change(action string, port uint16, name string, local uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.rules[port]
	if action != "create" && !exists {
		return errors.New("映射不存在")
	}
	next := old
	switch action {
	case "create":
		if exists {
			return errors.New("该端口已有映射")
		}
		next = rule{Name: strings.TrimSpace(name), Port: port, LocalPort: local, Token: rand.Text()}
		if !next.valid() {
			return errors.New("请填写映射名称和有效端口，映射端口须为 1024–65535")
		}
		ln, err := s.listen(port)
		if err != nil {
			return errors.New("映射端口已占用或无法监听")
		}
		ln.Close()
	case "pause":
		next.Paused = true
	case "resume":
		next.Paused = false
	case "delete":
		delete(s.rules, port)
	default:
		return errors.New("操作无效")
	}
	if action != "delete" {
		s.rules[port] = next
	}
	if err := s.save(); err != nil {
		if exists {
			s.rules[port] = old
		} else {
			delete(s.rules, port)
		}
		return fmt.Errorf("保存失败: %w", err)
	}
	delete(s.failures, port)
	if b := s.online[port]; b != nil && (next.Paused || action == "delete") {
		b.Close()
		delete(s.online, port)
	}
	return nil
}

func (s *Store) Authorized(port uint16, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rules[port].allows(token)
}

func (r rule) allows(token string) bool {
	return !r.Paused && r.Token != "" && subtle.ConstantTimeCompare([]byte(r.Token), []byte(token)) == 1
}

func (s *Store) Activate(port uint16, token string, conn net.Conn) (*tunnel.Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Authorization can change between the SSH handshake and the start request.
	if !s.rules[port].allows(token) {
		return nil, errors.New("映射已停用")
	}
	if s.online[port] != nil {
		return nil, errors.New("已有客户端连接")
	}
	listener, err := s.listen(port)
	if err != nil {
		s.failures[port] = "端口不可用"
		return nil, errors.New("映射端口不可用")
	}
	delete(s.failures, port)
	b := &tunnel.Binding{Listener: listener, Transport: conn}
	s.online[port] = b
	return b, nil
}

func (s *Store) Deactivate(port uint16, b *tunnel.Binding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.online[port] == b {
		b.Close()
		delete(s.online, port)
	}
}

func (s *Store) config(port uint16, addr string) (tunnel.Config, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rules[port]
	return tunnel.Config{
		Server:    addr,
		HostKey:   string(ssh.MarshalAuthorizedKey(s.Signer.PublicKey())),
		Port:      port,
		LocalPort: r.LocalPort,
		Token:     r.Token,
	}, ok
}

type view struct {
	Name            string
	Port, LocalPort uint16
	Paused, Online  bool
	Error           string
	Active          int64
}

func (s *Store) list() []view {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]view, 0, len(s.rules))
	for p, r := range s.rules {
		row := view{Name: r.Name, Port: p, LocalPort: r.LocalPort, Paused: r.Paused, Error: s.failures[p]}
		if b := s.online[p]; b != nil {
			row.Online = true
			row.Active = b.Active.Load()
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b view) int { return int(a.Port) - int(b.Port) })
	return rows
}
