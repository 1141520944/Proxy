package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/1141520944/proxy/v2/internal/server"
	"github.com/1141520944/proxy/v2/internal/tunnel"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	admin := flag.String("admin", "127.0.0.1:8088", "管理后台地址（仅限回环 IP）")
	listen := flag.String("listen", "127.0.0.1:7000", "客户端接入地址")
	advertise := flag.String("server", "", "写入客户端配置的地址，例如 proxy.example.com:7000")
	bind := flag.String("bind", "127.0.0.1", "映射端口监听 IP，公网使用 0.0.0.0")
	dir := flag.String("data", "data", "持久化目录")
	flag.Parse()
	host, _, err := net.SplitHostPort(*admin)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return errors.New("-admin 只允许回环 IP:端口")
	}
	control, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer control.Close()
	if *advertise == "" {
		*advertise = control.Addr().String()
	}
	host, port, err := net.SplitHostPort(*advertise)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || strings.ContainsAny(host, " /\\?#@") || net.ParseIP(host).IsUnspecified() || e != nil || n == 0 {
		return errors.New("请用 -server 指定客户端可访问的 IP 或域名和端口，例如 proxy.example.com:7000")
	}
	web, err := net.Listen("tcp", *admin)
	if err != nil {
		return err
	}
	defer web.Close()
	store, err := server.Open(*dir, net.ParseIP(*bind))
	if err != nil {
		return err
	}
	console := &http.Server{
		Handler:      store.Handler(*advertise),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 2 * time.Minute,
		IdleTimeout:  60 * time.Second,
	}
	log.Printf("管理后台 http://%s  用户 admin  密码文件 %s", web.Addr(), filepath.Join(*dir, "admin.txt"))
	log.Printf("客户端接入 %s  配置地址 %s  映射监听 %s", control.Addr(), *advertise, *bind)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- tunnel.Serve(ctx, control, store.Signer, store); cancel() }()
	go func() { done <- console.Serve(web); cancel() }()
	<-ctx.Done()
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := console.Shutdown(shutdown); err != nil {
		return err
	}
	for range 2 {
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("服务异常退出: %w", err)
		}
	}
	return nil
}
