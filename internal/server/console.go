package server

import (
	"archive/zip"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
)

//go:embed clients/* index.html console.js console.css
var assets embed.FS
var index = template.Must(template.ParseFS(assets, "index.html"))

type platform struct{ ID, Name string }

func available() []platform {
	var result []platform
	for _, p := range []platform{
		{"windows-amd64", "Windows · x64"},
		{"windows-arm64", "Windows · ARM64"},
		{"darwin-arm64", "macOS · Apple 芯片"},
		{"darwin-amd64", "macOS · Intel"},
		{"linux-amd64", "Linux · x64"},
		{"linux-arm64", "Linux · ARM64"},
	} {
		if f, err := assets.Open("clients/" + p.ID + ".zip"); err == nil {
			f.Close()
			result = append(result, p)
		}
	}
	return result
}

func parsePort(text string) uint16 {
	n, err := strconv.ParseUint(text, 10, 16)
	if err != nil {
		return 0
	}
	return uint16(n)
}

func (s *Store) Handler(addr string) http.Handler {
	platforms := available()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data := struct {
			Server, Bind, Error string
			Rows                []view
			Platforms           []platform
			Public              bool
		}{addr, s.bind.String(), r.URL.Query().Get("error"), s.list(), platforms, !s.bind.IsLoopback()}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := index.Execute(w, data); err != nil {
			log.Printf("页面渲染失败: %v", err)
		}
	})
	for _, file := range []string{"console.js", "console.css"} {
		mux.HandleFunc("GET /"+file, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, assets, file)
		})
	}
	mux.HandleFunc("GET /api/tunnels", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.list())
	})
	mux.HandleFunc("POST /tunnels", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "表单无效", 400)
			return
		}
		field := r.PostForm.Get
		err := s.change(field("action"), parsePort(field("port")), field("name"), parsePort(field("local")))
		target := "/"
		if err != nil {
			target += "?error=" + url.QueryEscape(err.Error())
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
	mux.HandleFunc("GET /download/{port}", func(w http.ResponseWriter, r *http.Request) {
		port := parsePort(r.PathValue("port"))
		cfg, ok := s.config(port, addr)
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, _ := json.MarshalIndent(cfg, "", "  ")
		id := r.URL.Query().Get("platform")
		if id == "config" {
			w.Header().Set("Content-Disposition", `attachment; filename="client.json"`)
			w.Header().Set("Content-Type", "application/json")
			w.Write(data)
			return
		}
		for _, p := range platforms {
			if id == p.ID {
				w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="proxy-client-%d-%s.zip"`, port, id))
				w.Header().Set("Content-Type", "application/zip")
				if err := bundle(w, id, data); err != nil {
					log.Printf("打包失败: %v", err)
				}
				return
			}
		}
		http.Error(w, "平台不可用", 400)
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		user, pw, ok := r.BasicAuth()
		if !ok || user != "admin" || subtle.ConstantTimeCompare([]byte(pw), []byte(s.admin)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Proxy"`)
			http.Error(w, "请使用 admin 和数据目录下 admin.txt 中的密码登录", http.StatusUnauthorized)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// Copy precompressed programs without recompressing them for each download.
func bundle(w io.Writer, id string, config []byte) error {
	file, err := assets.Open("clients/" + id + ".zip")
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	src, err := zip.NewReader(file.(io.ReaderAt), stat.Size())
	if err != nil {
		return err
	}
	out := zip.NewWriter(w)
	for _, entry := range src.File {
		if err := out.Copy(entry); err != nil {
			return err
		}
	}
	header := &zip.FileHeader{Name: "client.json", Method: zip.Store}
	header.SetMode(0600)
	dst, err := out.CreateHeader(header)
	if err != nil {
		return err
	}
	if _, err := dst.Write(config); err != nil {
		return err
	}
	return out.Close()
}
