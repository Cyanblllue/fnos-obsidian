package server

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"fnos-obsidian/internal/auth"
	"fnos-obsidian/internal/config"
	"fnos-obsidian/internal/vault"
	"fnos-obsidian/internal/web"
)

type Server struct {
	store   *config.Store
	authMgr *auth.Manager
	appRoot string
	static  fs.FS
	mux     *http.ServeMux
}

func New(store *config.Store, appRoot string) (*Server, error) {
	sub, err := fs.Sub(web.StaticFS, "static")
	if err != nil {
		return nil, err
	}
	s := &Server{
		store:   store,
		authMgr: auth.NewManager(store),
		appRoot: appRoot,
		static:  sub,
		mux:     http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	// Public auth routes
	s.mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("/api/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	// Protected routes
	s.mux.HandleFunc("/api/auth/password", s.requireAuth(s.handleAuthPassword))
	s.mux.HandleFunc("/api/vaults", s.requireAuth(s.handleVaults))
	s.mux.HandleFunc("/api/vaults/select", s.requireAuth(s.handleVaultSelect))
	s.mux.HandleFunc("/api/vaults/rename", s.requireAuth(s.handleVaultRename))
	s.mux.HandleFunc("/api/fs/browse", s.requireAuth(s.handleFSBrowse))
	s.mux.HandleFunc("/api/tree", s.requireAuth(s.handleTree))
	s.mux.HandleFunc("/api/note", s.requireAuth(s.handleNote))
	s.mux.HandleFunc("/api/note/rename", s.requireAuth(s.handleNoteRename))
	s.mux.HandleFunc("/api/resolve", s.requireAuth(s.handleResolve))
	s.mux.HandleFunc("/api/attachment", s.requireAuth(s.handleAttachment))
	s.mux.HandleFunc("/api/upload", s.requireAuth(s.handleUpload))
	s.mux.HandleFunc("/api/search", s.requireAuth(s.handleSearch))
	s.mux.HandleFunc("/api/appearance", s.requireAuth(s.handleAppearance))
	s.mux.HandleFunc("/api/appearance/css", s.requireAuth(s.handleAppearanceCSS))

	// Embedded frontend assets
	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.store.HasPassword() {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":       "尚未初始化访问密码",
				"needSetup":   true,
				"needLogin":   true,
			})
			return
		}
		if !s.authMgr.VerifyRequest(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":     "会话已锁定或过期，请重新输入访问密码",
				"needLogin": true,
			})
			return
		}
		next(w, r)
	}
}

func clientKey(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return "local"
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hasPwd := s.store.HasPassword()
	authed := hasPwd && s.authMgr.VerifyRequest(r)
	resp := map[string]any{
		"hasPassword":   hasPwd,
		"authenticated": authed,
	}
	if authed {
		snap := s.store.Snapshot()
		resp["vaults"] = snap.Vaults
		resp["activeVaultId"] = snap.ActiveVaultID
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleAuthSetup only works when no password has been set yet (fallback if installed outside wizard).
func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if s.store.HasPassword() {
		writeError(w, http.StatusForbidden, "访问密码已设置，请直接登录")
		return
	}
	var req struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := s.store.SetPassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token, ttl, err := s.authMgr.IssueToken(req.Remember)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	auth.SetSessionCookie(w, token, ttl, req.Remember)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	ck := clientKey(r)
	if err := s.authMgr.CheckRateLimit(ck); err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	var req struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !s.store.VerifyPassword(req.Password) {
		s.authMgr.RecordLoginResult(ck, false)
		writeError(w, http.StatusUnauthorized, "访问密码错误")
		return
	}
	s.authMgr.RecordLoginResult(ck, true)
	token, ttl, err := s.authMgr.IssueToken(req.Remember)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成登录令牌失败")
		return
	}
	auth.SetSessionCookie(w, token, ttl, req.Remember)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !s.store.VerifyPassword(req.OldPassword) {
		writeError(w, http.StatusUnauthorized, "当前密码不正确")
		return
	}
	if err := s.store.SetPassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token, ttl, err := s.authMgr.IssueToken(true)
	if err == nil {
		auth.SetSessionCookie(w, token, ttl, true)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleVaults(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		snap := s.store.Snapshot()
		roots := vault.DiscoverRoots(s.appRoot)
		candidates := vault.ScanCandidates(roots)
		writeJSON(w, http.StatusOK, map[string]any{
			"vaults":        snap.Vaults,
			"activeVaultId": snap.ActiveVaultID,
			"roots":         roots,
			"candidates":    candidates,
		})

	case http.MethodPost:
		var req struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		cleanPath, writable, err := vault.ValidateVaultDir(req.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		entry, err := s.store.AddOrSelectVault(cleanPath, strings.TrimSpace(req.Name))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"vault":    entry,
			"writable": writable,
		})

	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeError(w, http.StatusBadRequest, "缺少 vault id")
			return
		}
		if err := s.store.RemoveVault(id); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		snap := s.store.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"vaults":        snap.Vaults,
			"activeVaultId": snap.ActiveVaultID,
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleVaultSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	v, err := s.store.SelectVault(req.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vault": v})
}

func (s *Server) handleVaultRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	var req struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Vault 名称不能为空")
		return
	}
	v, err := s.store.RenameVault(strings.TrimSpace(req.ID), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vault": v})
}

func (s *Server) handleFSBrowse(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("path"))
	if target == "" {
		roots := vault.DiscoverRoots(s.appRoot)
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    "",
			"roots":   roots,
			"entries": []vault.DirEntryInfo{},
		})
		return
	}
	clean, isVault, writable, entries, err := vault.BrowseDirectory(target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	parent := filepath.Dir(clean)
	if parent == clean {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":     clean,
		"parent":   parent,
		"isVault":  isVault,
		"writable": writable,
		"entries":  entries,
	})
}

func (s *Server) activeVaultOrError(w http.ResponseWriter) (config.VaultEntry, bool) {
	v, ok := s.store.ActiveVault()
	if !ok {
		writeJSON(w, http.StatusPreconditionRequired, map[string]any{
			"error":     "尚未绑定 Vault 笔记库，请先选择目录",
			"needVault": true,
		})
		return config.VaultEntry{}, false
	}
	return v, true
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	summary, err := vault.BuildSummary(v.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":      err.Error(),
			"vaultError": true,
			"vault":      v,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"vault":   v,
		"summary": summary,
	})
}

func (s *Server) handleNote(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}

	switch r.Method {
	case http.MethodGet:
		rel := strings.TrimSpace(r.URL.Query().Get("path"))
		if rel == "" {
			writeError(w, http.StatusBadRequest, "缺少笔记路径")
			return
		}
		abs, cleanRel, err := vault.SafeJoin(v.Path, rel)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		info, err := os.Stat(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusNotFound, "笔记不存在："+cleanRel)
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if info.IsDir() {
			writeError(w, http.StatusBadRequest, "不能以笔记形式打开文件夹")
			return
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		backlinks := vault.FindBacklinks(v.Path, cleanRel)
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      cleanRel,
			"title":     strings.TrimSuffix(filepath.Base(cleanRel), filepath.Ext(cleanRel)),
			"content":   string(raw),
			"modTime":   info.ModTime().Unix(),
			"backlinks": backlinks,
		})

	case http.MethodPut:
		var req struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if strings.TrimSpace(req.Path) == "" {
			writeError(w, http.StatusBadRequest, "笔记路径不能为空")
			return
		}
		abs, cleanRel, err := vault.SafeJoin(v.Path, req.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "没有写入权限，请在飞牛「应用设置 -> 文件夹权限」中开启该文件夹的读写权限")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := os.WriteFile(abs, []byte(req.Content), 0644); err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "保存失败：没有文件写入权限，请检查飞牛文件夹权限设置")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		info, _ := os.Stat(abs)
		var mtime int64
		if info != nil {
			mtime = info.ModTime().Unix()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"path":    cleanRel,
			"modTime": mtime,
		})

	case http.MethodPost:
		var req struct {
			Path    string `json:"path"`
			Type    string `json:"type"` // "note" | "folder"
			Content string `json:"content"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		targetRel := strings.TrimSpace(req.Path)
		if targetRel == "" {
			writeError(w, http.StatusBadRequest, "名称不能为空")
			return
		}
		if req.Type != "folder" && !strings.HasSuffix(strings.ToLower(targetRel), ".md") {
			targetRel += ".md"
		}
		abs, cleanRel, err := vault.SafeJoin(v.Path, targetRel)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := os.Stat(abs); err == nil {
			writeError(w, http.StatusConflict, "同名笔记或文件夹已存在："+cleanRel)
			return
		}
		if req.Type == "folder" {
			if err := os.MkdirAll(abs, 0755); err != nil {
				if os.IsPermission(err) {
					writeError(w, http.StatusForbidden, "没有写入权限，请在飞牛应用设置中赋予读写权限")
					return
				}
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": cleanRel, "type": "folder"})
			return
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := os.WriteFile(abs, []byte(req.Content), 0644); err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "创建失败：没有写入权限，请在飞牛应用设置中赋予读写权限")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": cleanRel, "type": "note"})

	case http.MethodDelete:
		rel := strings.TrimSpace(r.URL.Query().Get("path"))
		if rel == "" {
			writeError(w, http.StatusBadRequest, "缺少路径参数")
			return
		}
		abs, cleanRel, err := vault.SafeJoin(v.Path, rel)
		if err != nil || cleanRel == "" {
			writeError(w, http.StatusBadRequest, "非法删除路径")
			return
		}
		if err := os.RemoveAll(abs); err != nil {
			if os.IsPermission(err) {
				writeError(w, http.StatusForbidden, "删除失败：没有文件夹读写权限")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleNoteRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	var req struct {
		OldPath string `json:"oldPath"`
		NewPath string `json:"newPath"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	oldAbs, oldClean, err := vault.SafeJoin(v.Path, req.OldPath)
	if err != nil || oldClean == "" {
		writeError(w, http.StatusBadRequest, "原路径不合法")
		return
	}
	info, err := os.Stat(oldAbs)
	if err != nil {
		writeError(w, http.StatusNotFound, "原文件或文件夹不存在")
		return
	}
	newTarget := strings.TrimSpace(req.NewPath)
	if !info.IsDir() && strings.HasSuffix(strings.ToLower(oldClean), ".md") && !strings.HasSuffix(strings.ToLower(newTarget), ".md") {
		newTarget += ".md"
	}
	newAbs, newClean, err := vault.SafeJoin(v.Path, newTarget)
	if err != nil || newClean == "" {
		writeError(w, http.StatusBadRequest, "新路径不合法")
		return
	}
	if _, err := os.Stat(newAbs); err == nil {
		writeError(w, http.StatusConflict, "目标名称已存在："+newClean)
		return
	}
	if err := os.MkdirAll(filepath.Dir(newAbs), 0755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		if os.IsPermission(err) {
			writeError(w, http.StatusForbidden, "重命名失败：没有写入权限")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"oldPath": oldClean,
		"newPath": newClean,
	})
}

func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	link := r.URL.Query().Get("link")
	from := r.URL.Query().Get("from")
	resolvedPath, heading, exists := vault.ResolveWikiNote(v.Path, link, from)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    resolvedPath,
		"heading": heading,
		"exists":  exists,
	})
}

func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	target := r.URL.Query().Get("target")
	from := r.URL.Query().Get("from")
	abs, _, err := vault.ResolveAttachment(v.Path, target, from)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, abs)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "解析上传文件失败")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "未读取到上传文件")
		return
	}
	defer file.Close()

	notePath := r.FormValue("notePath")
	savedRel, mdEmbed, err := vault.SavePastedAttachment(v.Path, notePath, header.Filename, file)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     savedRel,
		"markdown": mdEmbed,
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	q := r.URL.Query().Get("q")
	results, err := vault.SearchVault(v.Path, q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
	})
}

func (s *Server) handleAppearance(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	info, err := vault.ReadAppearance(v.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleAppearanceCSS(w http.ResponseWriter, r *http.Request) {
	v, ok := s.activeVaultOrError(w)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	name := r.URL.Query().Get("name")
	abs, err := vault.ResolveAppearanceCSS(v.Path, kind, name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	upath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if upath == "" || upath == "." {
		upath = "index.html"
	}
	data, err := fs.ReadFile(s.static, upath)
	if err != nil {
		// SPA fallback to index.html for unknown non-API routes
		if !strings.HasPrefix(upath, "api/") && !strings.Contains(path.Base(upath), ".") {
			data, err = fs.ReadFile(s.static, "index.html")
			upath = "index.html"
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}

	ext := strings.ToLower(filepath.Ext(upath))
	ctype := mime.TypeByExtension(ext)
	switch ext {
	case ".html":
		ctype = "text/html; charset=utf-8"
		w.Header().Set("Cache-Control", "no-cache")
	case ".css":
		ctype = "text/css; charset=utf-8"
		w.Header().Set("Cache-Control", "public, max-age=300")
	case ".js":
		ctype = "application/javascript; charset=utf-8"
		w.Header().Set("Cache-Control", "public, max-age=300")
	case ".svg":
		ctype = "image/svg+xml"
	case ".png":
		ctype = "image/png"
	}
	if ctype != "" {
		w.Header().Set("Content-Type", ctype)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 16*1024*1024))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{
		"error": msg,
	})
}
