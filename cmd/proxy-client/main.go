package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/1141520944/proxy/v2/internal/tunnel"
)

func main() {
	path := flag.String("config", "", "后台下载的配置文件，默认依次查找程序目录和工作目录下的 client.json")
	flag.Parse()
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	config, err := loadConfig(*path, filepath.Dir(exe))
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := config.Run(ctx); err != nil {
		log.Fatal(err)
	}
}

func loadConfig(path, exeDir string) (tunnel.Config, error) {
	var cfg tunnel.Config
	explicit := path != ""
	if !explicit {
		path = filepath.Join(exeDir, "client.json")
	}
	data, err := os.ReadFile(path)
	// GoLand and go run put the executable in a temporary directory.
	// Never silently switch credentials if a selected file is invalid.
	if !explicit && errors.Is(err, os.ErrNotExist) {
		path, err = filepath.Abs("client.json")
		if err != nil {
			return cfg, err
		}
		data, err = os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return cfg, fmt.Errorf("未找到 client.json。请先启动 proxy-server，在管理后台创建映射，下载「仅配置文件」并保存到 %s，或用 -config 指定文件路径", path)
		}
	}
	if err != nil {
		return cfg, fmt.Errorf("读取配置失败: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("解析配置 %s 失败: %w", path, err)
	}
	log.Printf("已加载配置 %s", path)
	return cfg, nil
}
