package main

import (
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

//go:embed web/dist
var content embed.FS

// App 封装应用的核心依赖（数据库、会话等）
type App struct {
	DB       *sql.DB
	sessions map[string]sessionEntry
	mu       sync.RWMutex
	Scanner  *Scanner
}

// sessionEntry 会话结构
type sessionEntry struct {
	Username string
	ExpireAt time.Time
}

// apiError 通用错误响应
type apiError struct {
	Error string `json:"error"`
}

// apiOK 通用成功响应
type apiOK struct {
	OK bool `json:"ok"`
}

// loginRequest 登录请求体
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// folder 代表 folders 表记录
type folder struct {
	ID           int64    `json:"id"`
	Path         string   `json:"path"`
	ExcludePaths []string `json:"exclude_paths"`
	Extensions   []string `json:"extensions"`
	Status       string   `json:"status"`
	ScannedAt    string   `json:"scanned_at,omitempty"`
	FileCount    int64    `json:"file_count"`
	Size         int64    `json:"size"`
	CreatedAt    string   `json:"created_at"`
}

// writeJSON 写入 JSON 响应
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// randomToken 生成会话令牌
func randomToken() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ensureRuntimeDirs 确保运行时目录存在（data、logs）
func ensureRuntimeDirs() error {
	runtimeDirs := []string{
		filepath.Join(".", "data"),
		filepath.Join(".", "logs"),
	}
	for _, d := range runtimeDirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// openDB 打开并初始化 SQLite 数据库
func openDB() (*sql.DB, error) {
	if err := ensureRuntimeDirs(); err != nil {
		return nil, err
	}
	dbPath := filepath.Join("data", "dupscan.db")
	// 开启外键约束支持
	db, err := sql.Open("sqlite", dbPath+"?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// migrate 迁移并创建表结构
func migrate(db *sql.DB) error {
	schema := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			created_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			path TEXT NOT NULL,
			exclude_paths TEXT NOT NULL DEFAULT '[]',
			extensions TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'idle',
			scanned_at DATETIME,
			file_count INTEGER DEFAULT 0,
			size INTEGER DEFAULT 0,
			created_at DATETIME NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS files (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL,
			path TEXT NOT NULL,
			filename TEXT NOT NULL,
			size INTEGER NOT NULL,
			modified_at DATETIME NOT NULL,
			md5 TEXT NOT NULL,
			content_hash TEXT NOT NULL DEFAULT '',
			content_size INTEGER DEFAULT -1,
			created_at DATETIME NOT NULL,
			FOREIGN KEY(folder_id) REFERENCES folders(id) ON DELETE CASCADE
		);`,
	}
	for _, stmt := range schema {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	
	// Add new columns to folders if they don't exist (for migration)
	_, _ = db.Exec("ALTER TABLE folders ADD COLUMN status TEXT NOT NULL DEFAULT 'idle'")
	_, _ = db.Exec("ALTER TABLE folders ADD COLUMN scanned_at DATETIME")
	_, _ = db.Exec("ALTER TABLE folders ADD COLUMN file_count INTEGER DEFAULT 0")
	_, _ = db.Exec("ALTER TABLE folders ADD COLUMN size INTEGER DEFAULT 0")
	
	// Add content_hash to files
	_, _ = db.Exec("ALTER TABLE files ADD COLUMN content_hash TEXT NOT NULL DEFAULT ''")
	// Add content_size to files
	_, _ = db.Exec("ALTER TABLE files ADD COLUMN content_size INTEGER DEFAULT -1")
	
	return nil
}

// getUserByName 根据用户名查询用户
func getUserByName(db *sql.DB, username string) (id int64, hash string, err error) {
	row := db.QueryRow("SELECT id, password_hash FROM users WHERE username = ?", username)
	if err = row.Scan(&id, &hash); err != nil {
		return 0, "", err
	}
	return id, hash, nil
}

// usersCount 返回用户数量
func usersCount(db *sql.DB) (int64, error) {
	row := db.QueryRow("SELECT COUNT(1) FROM users")
	var c int64
	if err := row.Scan(&c); err != nil {
		return 0, err
	}
	return c, nil
}

// createUser 创建用户
func createUser(db *sql.DB, username, password string) error {
	if username == "" || password == "" {
		return errors.New("invalid username or password")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = db.Exec(
		"INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)",
		username, string(hash), time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

// setSession 为用户设置会话 cookie
func (a *App) setSession(w http.ResponseWriter, username string) error {
	token, err := randomToken()
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.sessions[token] = sessionEntry{Username: username, ExpireAt: time.Now().Add(24 * time.Hour)}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		Path:     "/",
		MaxAge:   24 * 3600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// clearSession 清除会话
func (a *App) clearSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("session"); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// isAuthed 检查是否已认证
func (a *App) isAuthed(r *http.Request) (bool, string) {
	c, err := r.Cookie("session")
	if err != nil || c.Value == "" {
		return false, ""
	}
	a.mu.RLock()
	entry, ok := a.sessions[c.Value]
	a.mu.RUnlock()
	if !ok || time.Now().After(entry.ExpireAt) {
		return false, ""
	}
	return true, entry.Username
}

// handleLogin 处理登录逻辑（若无用户则用首次登录创建）
func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	count, err := usersCount(a.DB)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	if count == 0 {
		if err := createUser(a.DB, req.Username, req.Password); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "create user failed"})
			return
		}
	}
	_, hash, err := getUserByName(a.DB, req.Username)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "invalid credentials"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "invalid credentials"})
		return
	}
	if err := a.setSession(w, req.Username); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "session error"})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleLogout 处理登出逻辑
func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	a.clearSession(w, r)
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleAuthStatus 返回认证状态
func (a *App) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	ok, username := a.isAuthed(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"logged_in": ok,
		"username":  username,
	})
}

// handleGetFolders 获取文件夹列表
func (a *App) handleGetFolders(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	rows, err := a.DB.Query("SELECT id, path, exclude_paths, extensions, status, scanned_at, file_count, size, created_at FROM folders ORDER BY id DESC")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	defer rows.Close()
	var list []folder
	for rows.Next() {
		var f folder
		var excl, exts string
		var scannedAt sql.NullString
		if err := rows.Scan(&f.ID, &f.Path, &excl, &exts, &f.Status, &scannedAt, &f.FileCount, &f.Size, &f.CreatedAt); err != nil {
			log.Printf("scan error for folder %d: %v", f.ID, err) // 服务端日志
			// 继续处理下一个，而不是直接中断返回错误，这样至少能显示部分数据
			// 或者返回详细错误给前端调试
			// 这里选择记录错误并继续，或者把错误字段设为默认值
			// 但 rows.Scan 失败通常意味着列不匹配，继续可能也会错。
			// 既然现在是调试阶段，返回具体错误给前端。
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "scan error: " + err.Error()})
			return
		}
		if scannedAt.Valid {
			f.ScannedAt = scannedAt.String
		}
		_ = json.Unmarshal([]byte(excl), &f.ExcludePaths)
		_ = json.Unmarshal([]byte(exts), &f.Extensions)
		list = append(list, f)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// addFolderRequest 添加文件夹请求体
type addFolderRequest struct {
	Path         string   `json:"path"`
	ExcludePaths []string `json:"exclude_paths"`
	Extensions   []string `json:"extensions"`
}

// handleAddFolder 添加文件夹
func (a *App) handleAddFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	var req addFolderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if req.Path == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "path required"})
		return
	}
	
	// Check for duplicates
	var exists int
	if err := a.DB.QueryRow("SELECT COUNT(1) FROM folders WHERE path = ?", req.Path).Scan(&exists); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	if exists > 0 {
		writeJSON(w, http.StatusConflict, apiError{Error: "folder path already exists"})
		return
	}

	exclJSON, _ := json.Marshal(req.ExcludePaths)
	extsJSON, _ := json.Marshal(normalizeExts(req.Extensions))
	_, err := a.DB.Exec(
		"INSERT INTO folders (path, exclude_paths, extensions, created_at) VALUES (?, ?, ?, ?)",
		req.Path, string(exclJSON), string(extsJSON), time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// normalizeExts 规范化扩展名（去点、转小写）
func normalizeExts(exts []string) []string {
	out := make([]string, 0, len(exts))
	for _, e := range exts {
		e = strings.TrimSpace(strings.ToLower(e))
		e = strings.TrimPrefix(e, ".")
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// handleUpdateFolder 更新文件夹
func (a *App) handleUpdateFolder(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/folders/")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	if id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid id"})
		return
	}

	var req addFolderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if req.Path == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "path required"})
		return
	}

	// Check if other folder has same path
	var exists int
	if err := a.DB.QueryRow("SELECT COUNT(1) FROM folders WHERE path = ? AND id != ?", req.Path, id).Scan(&exists); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	if exists > 0 {
		writeJSON(w, http.StatusConflict, apiError{Error: "folder path already exists"})
		return
	}

	exclJSON, _ := json.Marshal(req.ExcludePaths)
	extsJSON, _ := json.Marshal(normalizeExts(req.Extensions))

	_, err := a.DB.Exec(
		"UPDATE folders SET path = ?, exclude_paths = ?, extensions = ? WHERE id = ?",
		req.Path, string(exclJSON), string(extsJSON), id,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleDeleteFolder 删除文件夹
func (a *App) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	
	idStr := strings.TrimPrefix(r.URL.Path, "/api/folders/")
	id, _ := strconv.ParseInt(idStr, 10, 64)
	if id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid id"})
		return
	}

	if r.Method == http.MethodDelete {
		// 显式删除文件记录（虽然开启了外键，但双重保险）
		if _, err := a.DB.Exec("DELETE FROM files WHERE folder_id = ?", id); err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to delete files: " + err.Error()})
			return
		}
		
		if _, err := a.DB.Exec("DELETE FROM folders WHERE id = ?", id); err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, apiOK{OK: true})
		return
	} else if r.Method == http.MethodPut {
		a.handleUpdateFolder(w, r)
		return
	}
	
	writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
}

// handleScanStart 扫描启动
func (a *App) handleScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	// 这里的 start 现在需要 folder_id 参数
	// 格式：/api/scan/start?folder_id=123
	idStr := r.URL.Query().Get("folder_id")
	if idStr == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "folder_id required"})
		return
	}
	
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid folder_id"})
		return
	}
	
	if err := a.Scanner.StartFolderScan(id); err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleScanStop 扫描停止
func (a *App) handleScanStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	
	a.Scanner.Stop()
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleAnalyze 触发查重分析
func (a *App) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	
	if err := a.Scanner.AnalyzeDuplicates(); err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleAnalyzeDeep 触发深度查重（去除 EXIF）
func (a *App) handleAnalyzeDeep(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	
	if err := a.Scanner.AnalyzeDeep(); err != nil {
		writeJSON(w, http.StatusConflict, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, apiOK{OK: true})
}

// handleScanStatus 扫描状态
func (a *App) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, a.Scanner.GetState())
}

// DuplicateGroup 重复文件组
type DuplicateGroup struct {
	MD5   string   `json:"md5"`
	Size  int64    `json:"size"`
	Count int      `json:"count"`
	Files []FileMeta `json:"files"`
}

// FileMeta 文件元数据
type FileMeta struct {
	ID         int64  `json:"id"`
	FolderID   int64  `json:"folder_id"`
	Path       string `json:"path"`
	Filename   string `json:"filename"`
	ModifiedAt string `json:"modified_at"`
}

	// handleGetDuplicates 重复文件列表
func (a *App) handleGetDuplicates(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	mode := r.URL.Query().Get("mode") // "deep" or empty
	
	var query string
	if mode == "deep" {
		// 深度模式：使用 content_hash 查重
		// 注意：content_hash 为空的不参与查重
		query = `
			SELECT id, folder_id, path, filename, size, modified_at, content_hash 
			FROM files 
			WHERE content_hash IN (
				SELECT content_hash FROM files 
				WHERE content_hash != '' 
				GROUP BY content_hash 
				HAVING COUNT(*) > 1
			) 
			ORDER BY size DESC, content_hash
		`
	} else {
		// 普通模式：使用 md5 查重
		query = `
			SELECT id, folder_id, path, filename, size, modified_at, md5 
			FROM files 
			WHERE md5 IN (
				SELECT md5 FROM files 
				WHERE md5 != '' 
				GROUP BY md5 
				HAVING COUNT(*) > 1
			) 
			ORDER BY size DESC, md5
		`
	}

	rows, err := a.DB.Query(query)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	defer rows.Close()

	var groups []DuplicateGroup
	var currentGroup *DuplicateGroup

	for rows.Next() {
		var id, folderID, size int64
		var path, filename, hash string
		var modAt time.Time
		if err := rows.Scan(&id, &folderID, &path, &filename, &size, &modAt, &hash); err != nil {
			continue
		}

		fileMeta := FileMeta{
			ID:         id,
			FolderID:   folderID,
			Path:       path,
			Filename:   filename,
			ModifiedAt: modAt.Format(time.RFC3339),
		}

		if currentGroup == nil || currentGroup.MD5 != hash {
			if currentGroup != nil {
				groups = append(groups, *currentGroup)
			}
			currentGroup = &DuplicateGroup{
				MD5:   hash, // 复用 MD5 字段存储 content_hash
				Size:  size, // 注意：深度模式下，size 可能不完全一样，这里显示的是第一个文件的 size
				Count: 0,
				Files: []FileMeta{},
			}
		}
		currentGroup.Files = append(currentGroup.Files, fileMeta)
		currentGroup.Count++
	}
	if currentGroup != nil {
		groups = append(groups, *currentGroup)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"groups": groups,
	})
}

// handleCleanupPreview 清理预览
func (a *App) handleCleanupPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	var req struct {
		DeleteIDs []int64 `json:"delete_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if len(req.DeleteIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"files": []any{}, "total_size": 0})
		return
	}

	// 简单的查询构建，注意 ID 数量限制
	placeholders := make([]string, len(req.DeleteIDs))
	args := make([]any, len(req.DeleteIDs))
	for i, id := range req.DeleteIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf("SELECT id, path, size FROM files WHERE id IN (%s)", strings.Join(placeholders, ","))
	rows, err := a.DB.Query(query, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	defer rows.Close()

	type previewFile struct {
		ID   int64  `json:"id"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	var files []previewFile
	var totalSize int64
	for rows.Next() {
		var f previewFile
		if err := rows.Scan(&f.ID, &f.Path, &f.Size); err != nil {
			continue
		}
		files = append(files, f)
		totalSize += f.Size
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"files":      files,
		"total_size": totalSize,
	})
}

// handleCleanupExecute 执行清理
func (a *App) handleCleanupExecute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	var req struct {
		DeleteIDs []int64 `json:"delete_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid json"})
		return
	}
	if len(req.DeleteIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"deleted_count": 0, "freed_space": 0, "errors": []string{}})
		return
	}

	// 同样先查出来路径
	placeholders := make([]string, len(req.DeleteIDs))
	args := make([]any, len(req.DeleteIDs))
	for i, id := range req.DeleteIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	// 同时查询文件路径和所属文件夹的路径，以便计算相对路径和 .removed 位置
	query := fmt.Sprintf(`
		SELECT f.id, f.path, f.size, fo.path 
		FROM files f 
		JOIN folders fo ON f.folder_id = fo.id 
		WHERE f.id IN (%s)
	`, strings.Join(placeholders, ","))
	
	rows, err := a.DB.Query(query, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "db error"})
		return
	}
	defer rows.Close()

	type fileInfo struct {
		ID       int64
		Path     string
		Size     int64
		RootPath string
	}
	var files []fileInfo
	for rows.Next() {
		var f fileInfo
		if err := rows.Scan(&f.ID, &f.Path, &f.Size, &f.RootPath); err == nil {
			files = append(files, f)
		}
	}
	rows.Close()

	deletedCount := 0
	freedSpace := int64(0)
	var errs []string

	for _, f := range files {
		// 软删除逻辑：移动到 .removed 目录
		// 1. 确定目标路径
		// 假设 f.Path = /test/abc/111.txt, f.RootPath = /test
		// 相对路径 = abc/111.txt
		// 目标路径 = /test/.removed/abc/111.txt
		
		if !strings.HasPrefix(f.Path, f.RootPath) {
			// 异常情况，文件路径不在根目录下（可能是符号链接或配置变更），回退到物理删除？或者报错
			// 这里选择尝试物理删除或报错，为了安全起见，报错。
			errs = append(errs, fmt.Sprintf("path mismatch: %s not in %s", f.Path, f.RootPath))
			continue
		}
		
		relPath, err := filepath.Rel(f.RootPath, f.Path)
		if err != nil {
			errs = append(errs, fmt.Sprintf("rel path error %s: %v", f.Path, err))
			continue
		}
		
		destPath := filepath.Join(f.RootPath, ".removed", relPath)
		destDir := filepath.Dir(destPath)
		
		// 2. 创建目标目录
		if err := os.MkdirAll(destDir, 0755); err != nil {
			errs = append(errs, fmt.Sprintf("mkdir error %s: %v", destDir, err))
			continue
		}
		
		// 3. 移动文件
		// 安全检查：确保源文件存在
		if _, err := os.Stat(f.Path); err != nil {
			errs = append(errs, fmt.Sprintf("source file missing %s: %v", f.Path, err))
			continue
		}
		
		// 安全检查：确保目标路径不覆盖源文件（理论上由 .removed 保证，但防止 path 计算错误）
		if f.Path == destPath {
			errs = append(errs, fmt.Sprintf("source and dest are same %s", f.Path))
			continue
		}
		
		// 检查目标文件是否已存在，避免覆盖已有备份（虽然文件名重复概率低，但为了安全）
		if _, err := os.Stat(destPath); err == nil {
			// 目标已存在，添加时间戳后缀
			ext := filepath.Ext(destPath)
			base := strings.TrimSuffix(destPath, ext)
			destPath = fmt.Sprintf("%s_%d%s", base, time.Now().UnixNano(), ext)
		}

		if err := os.Rename(f.Path, destPath); err != nil {
			// 如果跨设备移动失败，尝试复制后删除
			// 简单起见，这里先只记录错误
			errs = append(errs, fmt.Sprintf("move failed %s -> %s: %v", f.Path, destPath, err))
			continue
		}
		
		// 再次确认源文件是否真的被移动了（不再存在于原位置）
		if _, err := os.Stat(f.Path); err == nil {
			// 严重错误：源文件还在！可能是复制而非移动，或者 Rename 行为异常
			// 这种情况下不能删除数据库记录
			errs = append(errs, fmt.Sprintf("CRITICAL: source file still exists after rename %s", f.Path))
			continue
		}
		
		// 删除数据库记录
		if _, err := a.DB.Exec("DELETE FROM files WHERE id = ?", f.ID); err != nil {
			errs = append(errs, fmt.Sprintf("failed to delete db record %d: %v", f.ID, err))
			// 注意：文件已经移走了，这里数据库删除失败会导致数据不一致，但文件确实“删”了（移走了）。
			// 实际场景下可能需要事务或者更严谨的处理。
		} else {
			deletedCount++
			freedSpace += f.Size
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_count": deletedCount,
		"freed_space":   freedSpace,
		"errors":        errs,
	})
}

// handleFileRequest 文件预览
func (a *App) handleFileRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	// path should be /api/files/:id/preview
	// e.g. /api/files/123/preview
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 5 || parts[4] != "preview" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid path"})
		return
	}
	idStr := parts[3]
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid id"})
		return
	}

	var path string
	if err := a.DB.QueryRow("SELECT path FROM files WHERE id = ?", id).Scan(&path); err != nil {
		writeJSON(w, http.StatusNotFound, apiError{Error: "file not found"})
		return
	}
	http.ServeFile(w, r, path)
}

// handleListDirectories 列出目录
func (a *App) handleListDirectories(w http.ResponseWriter, r *http.Request) {
	if ok, _ := a.isAuthed(r); !ok {
		writeJSON(w, http.StatusUnauthorized, apiError{Error: "unauthorized"})
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		// 默认使用用户主目录
		home, err := os.UserHomeDir()
		if err != nil {
			path = "/"
		} else {
			path = home
		}
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: err.Error()})
		return
	}

	type dirItem struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	var dirs []dirItem

	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, dirItem{
				Name: e.Name(),
				Path: filepath.Join(path, e.Name()),
			})
		}
	}

	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"current": path,
		"parent":  parent,
		"dirs":    dirs,
	})
}

// route 注册所有 API 路由
func (a *App) route() http.Handler {
	mux := http.NewServeMux()
	// Auth
	mux.HandleFunc("/api/auth/login", a.handleLogin)
	mux.HandleFunc("/api/auth/logout", a.handleLogout)
	mux.HandleFunc("/api/auth/status", a.handleAuthStatus)
	// Folders
	mux.HandleFunc("/api/folders", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			a.handleGetFolders(w, r)
		case http.MethodPost:
			a.handleAddFolder(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		}
	})
	mux.HandleFunc("/api/folders/", a.handleDeleteFolder)
	
	// Scan
	// POST /api/scan/start?folder_id=123
	mux.HandleFunc("/api/scan/start", a.handleScanStart)
	mux.HandleFunc("/api/scan/stop", a.handleScanStop)
	mux.HandleFunc("/api/scan/analyze", a.handleAnalyze)
	// POST /api/scan/analyze-deep
	mux.HandleFunc("/api/scan/analyze-deep", a.handleAnalyzeDeep)
	
	mux.HandleFunc("/api/scan/status", a.handleScanStatus)
	mux.HandleFunc("/api/duplicates", a.handleGetDuplicates)
	// Preview
	mux.HandleFunc("/api/files/", a.handleFileRequest)
	// Cleanup
	mux.HandleFunc("/api/cleanup/preview", a.handleCleanupPreview)
	mux.HandleFunc("/api/cleanup/execute", a.handleCleanupExecute)
	mux.HandleFunc("/api/fs/list", a.handleListDirectories)

	// Static files
	distFS, err := fs.Sub(content, "web/dist")
	if err != nil {
		log.Fatal(err)
	}
	fileServer := http.FileServer(http.FS(distFS))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// API paths are already matched by above handlers.
		// So this handles everything else.
		
		path := r.URL.Path
		if path == "/" {
			fileServer.ServeHTTP(w, r)
			return
		}
		
		// Check if file exists in distFS
		f, err := distFS.Open(strings.TrimPrefix(path, "/"))
		if err == nil {
			f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		
		// Fallback to index.html for SPA routing
		indexFile, err := distFS.Open("index.html")
		if err != nil {
			http.Error(w, "index.html not found", http.StatusInternalServerError)
			return
		}
		defer indexFile.Close()
		
		stat, _ := indexFile.Stat()
		if seeker, ok := indexFile.(io.ReadSeeker); ok {
			http.ServeContent(w, r, "index.html", stat.ModTime(), seeker)
		} else {
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
	})

	return mux
}

// checkPermissions 检查是否有 Full Disk Access 权限
func checkPermissions() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	
	// 检查 Full Disk Access 的更可靠方法是尝试读取 ~/Library/Safari
	// 这个目录通常严格需要 FDA 权限
	testDir := filepath.Join(home, "Library", "Safari")
	_, err = os.ReadDir(testDir)
	
	if err != nil {
		// 如果无法读取，很可能是没有权限
		if os.IsPermission(err) || strings.Contains(err.Error(), "operation not permitted") {
			fmt.Println("\n\033[31m⚠️  WARNING: Full Disk Access permission might be missing!\033[0m")
			fmt.Println("   The application failed to access protected system directories.")
			fmt.Println("   To ensure scanning and deletion works correctly, please grant Full Disk Access.")
			fmt.Println("   Go to: \033[1mSystem Settings -> Privacy & Security -> Full Disk Access\033[0m")
			
			// 尝试打开系统设置
			_ = exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles").Run()
			
			time.Sleep(3 * time.Second)
		}
	} else {
		// 权限检查通过
		fmt.Println("\033[32m✓ Full Disk Access permission check passed.\033[0m")
	}
}

// main 程序入口，启动 HTTP 服务
func main() {
	checkPermissions()
	db, err := openDB()
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()
	app := &App{
		DB:       db,
		sessions: make(map[string]sessionEntry),
		Scanner:  NewScanner(db),
	}
	addr := ":8080"
	if p := os.Getenv("PORT"); p != "" {
		addr = ":" + p
	}
	s := &http.Server{
		Addr:              addr,
		Handler:           app.route(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("dupscan server listening on %s", addr)
	if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
}
