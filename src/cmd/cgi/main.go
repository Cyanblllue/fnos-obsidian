package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// index.cgi acts as fnOS ThirdParty unified gateway adapter:
// Routes /cgi/ThirdParty/obsidian/index.cgi/<subpath>?<query> -> http://127.0.0.1:<port>/<subpath>?<query>
// Preserves full HTTP methods, cookies, multipart uploads, and binary image responses over same-origin HTTPS/FN Connect.
func main() {
	port := discoverPort()

	reqURI := os.Getenv("REQUEST_URI")
	queryStr := os.Getenv("QUERY_STRING")
	method := os.Getenv("REQUEST_METHOD")
	if method == "" {
		method = http.MethodGet
	}

	// If REQUEST_URI points directly to .../index.cgi without trailing slash, redirect to index.cgi/
	// so browser resolves relative CSS/JS/API paths cleanly under .../index.cgi/
	uriNoQuery := reqURI
	if qIdx := strings.Index(uriNoQuery, "?"); qIdx >= 0 {
		if queryStr == "" {
			queryStr = uriNoQuery[qIdx+1:]
		}
		uriNoQuery = uriNoQuery[:qIdx]
	}

	if strings.HasSuffix(uriNoQuery, "/index.cgi") {
		target := uriNoQuery + "/"
		if queryStr != "" {
			target += "?" + queryStr
		}
		fmt.Printf("Status: 302 Found\r\nLocation: %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n", target)
		return
	}

	subPath := "/"
	if idx := strings.Index(uriNoQuery, "index.cgi"); idx >= 0 {
		after := uriNoQuery[idx+len("index.cgi"):]
		if after != "" {
			if !strings.HasPrefix(after, "/") {
				after = "/" + after
			}
			subPath = after
		}
	} else if pathInfo := os.Getenv("PATH_INFO"); pathInfo != "" {
		subPath = pathInfo
	}

	upstreamURL := fmt.Sprintf("http://127.0.0.1:%s%s", port, subPath)
	if queryStr != "" {
		upstreamURL += "?" + queryStr
	}

	req, err := http.NewRequest(method, upstreamURL, os.Stdin)
	if err != nil {
		writeCGIError(500, "Failed to construct upstream request")
		return
	}

	if ct := os.Getenv("CONTENT_TYPE"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if cookie := os.Getenv("HTTP_COOKIE"); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if accept := os.Getenv("HTTP_ACCEPT"); accept != "" {
		req.Header.Set("Accept", accept)
	}
	if inm := os.Getenv("HTTP_IF_NONE_MATCH"); inm != "" {
		req.Header.Set("If-None-Match", inm)
	}
	if ims := os.Getenv("HTTP_IF_MODIFIED_SINCE"); ims != "" {
		req.Header.Set("If-Modified-Since", ims)
	}
	if ra := os.Getenv("REMOTE_ADDR"); ra != "" {
		req.Header.Set("X-Forwarded-For", ra)
	}

	client := &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		writeCGIError(502, "Obsidian 后台服务尚未就绪或正在重启，请稍后刷新重试（本地端口 "+port+"）")
		return
	}
	defer resp.Body.Close()

	fmt.Printf("Status: %d %s\r\n", resp.StatusCode, http.StatusText(resp.StatusCode))
	for k, vals := range resp.Header {
		kl := strings.ToLower(k)
		if kl == "transfer-encoding" || kl == "connection" || kl == "content-length" {
			continue
		}
		for _, v := range vals {
			fmt.Printf("%s: %s\r\n", k, v)
		}
	}
	fmt.Printf("\r\n")
	_, _ = io.Copy(os.Stdout, resp.Body)
}

func discoverPort() string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "port.txt"),
			filepath.Join(exeDir, "..", "..", "var", "port.txt"),
		)
	}
	candidates = append(candidates,
		"/var/apps/obsidian/target/ui/port.txt",
		"/var/apps/obsidian/var/port.txt",
	)
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil {
			s := strings.TrimSpace(string(raw))
			if s != "" {
				return s
			}
		}
	}
	return "3080"
}

func writeCGIError(code int, msg string) {
	fmt.Printf("Status: %d %s\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\n\r\n", code, http.StatusText(code))
	fmt.Printf("<!doctype html><html><head><meta charset='utf-8'><title>Obsidian</title><style>body{background:#1e1e1e;color:#dcddde;font-family:system-ui,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}.box{background:#262626;border:1px solid #3a3a3a;padding:24px 32px;border-radius:12px;max-width:460px;text-align:center}h3{color:#a882ff;margin-top:0}</style></head><body><div class='box'><h3>Obsidian 服务连接提示</h3><p>%s</p></div></body></html>", msg)
}
