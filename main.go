package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Password string `json:"-"`
	Salt     string `json:"-"`
}

type Session struct {
	Token     string
	UserID    int64
	ExpiresAt time.Time
}

type Node struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	ParentID int64  `json:"parent_id"`
	OwnerID  int64  `json:"owner_id"`
	IsPublic bool   `json:"is_public"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type Document struct {
	ID         int64  `json:"id"`
	NodeID     int64  `json:"node_id"`
	Content    string `json:"content"`
	Version    int    `json:"version"`
	LockUserID int64  `json:"lock_user_id"`
	LockUntil  string `json:"lock_until"`
}

type Version struct {
	ID        int64  `json:"id"`
	DocID     int64  `json:"doc_id"`
	Content   string `json:"content"`
	Version   int    `json:"version"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	CreatedAt string `json:"created_at"`
	Message   string `json:"message"`
}

type Comment struct {
	ID        int64     `json:"id"`
	DocID     int64     `json:"doc_id"`
	UserID    int64     `json:"user_id"`
	Username  string    `json:"username"`
	Content   string    `json:"content"`
	ParentID  int64     `json:"parent_id"`
	CreatedAt string    `json:"created_at"`
	Replies   []Comment `json:"replies,omitempty"`
}

type Permission struct {
	NodeID   int64  `json:"node_id"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	CanWrite bool   `json:"can_write"`
}

var (
	db        *sql.DB
	sessions  = make(map[string]*Session)
	sessionMu sync.Mutex
	ftsEnabled bool
)

func main() {
	var err error
	db, err = sql.Open("sqlite3", "./data/docs.db?_foreign_keys=1&_journal_mode=WAL")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	if err := initDB(); err != nil {
		log.Fatal("init db:", err)
	}

	recoverLocks()
	go cleanupSessions()
	go cleanupExpiredLocks()

	http.HandleFunc("/", handleRoot)
	http.HandleFunc("/api/register", handleRegister)
	http.HandleFunc("/api/login", handleLogin)
	http.HandleFunc("/api/logout", handleLogout)
	http.HandleFunc("/api/me", handleMe)
	http.HandleFunc("/api/users", handleUsers)
	http.HandleFunc("/api/nodes", handleNodes)
	http.HandleFunc("/api/nodes/", handleNodeByID)
	http.HandleFunc("/api/docs/", handleDocByID)
	http.HandleFunc("/api/versions/", handleVersions)
	http.HandleFunc("/api/rollback/", handleRollback)
	http.HandleFunc("/api/comments/", handleComments)
	http.HandleFunc("/api/search", handleSearch)
	http.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("./static"))))

	log.Println("Server starting on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func stripMarkdown(content string) string {
	plain := content
	plain = regexp.MustCompile("```[\\s\\S]*?```").ReplaceAllString(plain, "")
	plain = regexp.MustCompile("`[^`]*`").ReplaceAllString(plain, "")
	plain = regexp.MustCompile("^\\s*#{1,6}\\s+").ReplaceAllStringFunc(plain, func(s string) string { return "" })
	plain = regexp.MustCompile("\\*\\*([^*]+)\\*\\*").ReplaceAllString(plain, "$1")
	plain = regexp.MustCompile("\\*([^*]+)\\*").ReplaceAllString(plain, "$1")
	plain = regexp.MustCompile("~~([^~]+)~~").ReplaceAllString(plain, "$1")
	plain = regexp.MustCompile("\\[([^\\]]+)\\]\\([^)]+\\)").ReplaceAllString(plain, "$1")
	plain = regexp.MustCompile("^\\s*[-*+]\\s+").ReplaceAllStringFunc(plain, func(s string) string { return "" })
	plain = regexp.MustCompile("^\\s*\\d+\\.\\s+").ReplaceAllStringFunc(plain, func(s string) string { return "" })
	plain = regexp.MustCompile("^\\s*>\\s?").ReplaceAllStringFunc(plain, func(s string) string { return "" })
	plain = regexp.MustCompile("^\\s*\\|(.+)\\|\\s*$").ReplaceAllStringFunc(plain, func(s string) string {
		s = regexp.MustCompile("^\\s*\\|").ReplaceAllString(s, "")
		s = regexp.MustCompile("\\|\\s*$").ReplaceAllString(s, "")
		return strings.ReplaceAll(s, "|", " ")
	})
	plain = regexp.MustCompile("^\\s*---+\\s*$").ReplaceAllString(plain, "")
	plain = strings.TrimSpace(plain)
	return plain
}

func initDB() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT UNIQUE NOT NULL,
			password TEXT NOT NULL,
			salt TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS nodes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			type TEXT NOT NULL CHECK(type IN ('folder','doc')),
			parent_id INTEGER DEFAULT 0,
			owner_id INTEGER NOT NULL,
			is_public INTEGER DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(owner_id) REFERENCES users(id)
		)`,
		`CREATE TABLE IF NOT EXISTS documents (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			node_id INTEGER UNIQUE NOT NULL,
			content TEXT DEFAULT '',
			content_plain TEXT DEFAULT '',
			version INTEGER DEFAULT 1,
			lock_user_id INTEGER DEFAULT 0,
			lock_until DATETIME,
			FOREIGN KEY(node_id) REFERENCES nodes(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS document_locks (
			doc_id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			locked_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(doc_id) REFERENCES documents(id) ON DELETE CASCADE,
			FOREIGN KEY(user_id) REFERENCES users(id)
		)`,
		`CREATE TABLE IF NOT EXISTS versions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			doc_id INTEGER NOT NULL,
			content TEXT NOT NULL,
			version INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			message TEXT DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(doc_id) REFERENCES documents(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS comments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			doc_id INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			content TEXT NOT NULL,
			parent_id INTEGER DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(doc_id) REFERENCES documents(id) ON DELETE CASCADE,
			FOREIGN KEY(user_id) REFERENCES users(id)
		)`,
		`CREATE TABLE IF NOT EXISTS permissions (
			node_id INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			can_write INTEGER DEFAULT 0,
			PRIMARY KEY(node_id, user_id),
			FOREIGN KEY(node_id) REFERENCES nodes(id) ON DELETE CASCADE,
			FOREIGN KEY(user_id) REFERENCES users(id)
		)`,
	}

	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}

	db.Exec("ALTER TABLE documents ADD COLUMN content_plain TEXT DEFAULT ''")

	_, err := db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS docs_fts USING fts5(
		title, content_plain, node_id UNINDEXED,
		tokenize = 'unicode61'
	)`)
	ftsEnabled = err == nil

	var count int
	db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count)
	if count == 0 {
		salt1 := generateSalt()
		salt2 := generateSalt()
		stmts = []string{
			fmt.Sprintf(`INSERT INTO users (username, password, salt) VALUES ('admin', '%s', '%s')`, hashPassword("admin123", salt1), salt1),
			fmt.Sprintf(`INSERT INTO users (username, password, salt) VALUES ('alice', '%s', '%s')`, hashPassword("alice123", salt2), salt2),
		}
		for _, s := range stmts {
			db.Exec(s)
		}

		var adminID int64
		db.QueryRow("SELECT id FROM users WHERE username='admin'").Scan(&adminID)

		tx, _ := db.Begin()
		res, _ := tx.Exec(`INSERT INTO nodes (name, type, parent_id, owner_id, is_public) VALUES (?, ?, ?, ?, ?)`,
			"团队文档", "folder", 0, adminID, 1)
		rootID, _ := res.LastInsertId()

		res, _ = tx.Exec(`INSERT INTO nodes (name, type, parent_id, owner_id, is_public) VALUES (?, ?, ?, ?, ?)`,
			"欢迎使用", "doc", rootID, adminID, 1)
		welcomeNodeID, _ := res.LastInsertId()

		welcomeContent := "# 欢迎使用文档协作平台\n\n这是一个简单的团队文档协作工具。\n\n## 功能特点\n\n- **Markdown 编辑**：支持基础 Markdown 语法\n- **版本控制**：每次保存都会记录历史版本\n- **文档锁定**：防止多人编辑冲突\n- **评论系统**：支持文档级评论和回复\n- **权限管理**：公开或私有文档\n- **全文搜索**：基于 FTS5 的快速搜索\n\n开始创建你的第一篇文档吧！"
		res, _ = tx.Exec(`INSERT INTO documents (node_id, content, content_plain, version) VALUES (?, ?, ?, ?)`,
			welcomeNodeID, welcomeContent, stripMarkdown(welcomeContent), 1)
		docID, _ := res.LastInsertId()

		tx.Exec(`INSERT INTO versions (doc_id, content, version, user_id, message) VALUES (?, ?, ?, ?, ?)`,
			docID, welcomeContent, 1, adminID, "初始版本")

		if ftsEnabled {
			tx.Exec(`INSERT INTO docs_fts (title, content_plain, node_id) VALUES (?, ?, ?)`,
				"欢迎使用", stripMarkdown(welcomeContent), welcomeNodeID)
		}

		tx.Commit()
	}

	return nil
}

func generateSalt() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hashPassword(password, salt string) string {
	h := sha256.Sum256([]byte(password + salt))
	return hex.EncodeToString(h[:])
}

func generateToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func cleanupSessions() {
	for range time.Tick(time.Hour) {
		sessionMu.Lock()
		now := time.Now()
		for t, s := range sessions {
			if now.After(s.ExpiresAt) {
				delete(sessions, t)
			}
		}
		sessionMu.Unlock()
	}
}

func recoverLocks() {
	timeout := time.Now().Add(-10 * time.Minute)
	_, err := db.Exec(`
		DELETE FROM document_locks 
		WHERE locked_at < ?
	`, timeout.Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("recover locks error: %v", err)
	}

	_, err = db.Exec(`
		UPDATE documents 
		SET lock_user_id = 0, lock_until = NULL 
		WHERE id NOT IN (SELECT doc_id FROM document_locks)
	`)
	if err != nil {
		log.Printf("update documents locks error: %v", err)
	}

	rows, err := db.Query("SELECT doc_id, user_id FROM document_locks")
	if err == nil {
		defer rows.Close()
		var count int
		for rows.Next() {
			var docID, userID int64
			rows.Scan(&docID, &userID)
			newUntil := time.Now().Add(10 * time.Minute)
			db.Exec("UPDATE documents SET lock_user_id=?, lock_until=? WHERE id=?",
				userID, newUntil.Format("2006-01-02 15:04:05"), docID)
			count++
		}
		log.Printf("recovered %d active locks from database", count)
	}
}

func cleanupExpiredLocks() {
	for range time.Tick(time.Minute) {
		timeout := time.Now().Add(-10 * time.Minute)
		result, err := db.Exec(`
			DELETE FROM document_locks 
			WHERE locked_at < ?
		`, timeout.Format("2006-01-02 15:04:05"))
		if err != nil {
			log.Printf("cleanup locks error: %v", err)
			continue
		}
		affected, _ := result.RowsAffected()
		if affected > 0 {
			_, _ = db.Exec(`
				UPDATE documents 
				SET lock_user_id = 0, lock_until = NULL 
				WHERE id NOT IN (SELECT doc_id FROM document_locks)
			`)
			log.Printf("cleaned up %d expired locks", affected)
		}
	}
}

func getSession(r *http.Request) *Session {
	c, err := r.Cookie("session")
	if err != nil {
		return nil
	}
	sessionMu.Lock()
	defer sessionMu.Unlock()
	s, ok := sessions[c.Value]
	if !ok {
		return nil
	}
	if time.Now().After(s.ExpiresAt) {
		delete(sessions, c.Value)
		return nil
	}
	s.ExpiresAt = time.Now().Add(24 * time.Hour)
	return s
}

func requireAuth(w http.ResponseWriter, r *http.Request) *Session {
	s := getSession(r)
	if s == nil {
		sendJSON(w, http.StatusUnauthorized, map[string]string{"error": "未登录"})
		return nil
	}
	return s
}

func sendJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v interface{}) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	return json.Unmarshal(body, v)
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		http.ServeFile(w, r, "./static/index.html")
		return
	}
	if r.URL.Path == "/login" {
		http.ServeFile(w, r, "./static/index.html")
		return
	}
	http.NotFound(w, r)
}

func handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var data struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &data); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if strings.TrimSpace(data.Username) == "" || strings.TrimSpace(data.Password) == "" {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "用户名和密码不能为空"})
		return
	}

	salt := generateSalt()
	hashed := hashPassword(data.Password, salt)

	res, err := db.Exec("INSERT INTO users (username, password, salt) VALUES (?, ?, ?)",
		data.Username, hashed, salt)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "用户名已存在"})
		return
	}
	id, _ := res.LastInsertId()
	sendJSON(w, http.StatusOK, map[string]interface{}{"id": id, "username": data.Username})
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var data struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &data); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	var user User
	err := db.QueryRow("SELECT id, username, password, salt FROM users WHERE username=?", data.Username).
		Scan(&user.ID, &user.Username, &user.Password, &user.Salt)
	if err != nil {
		sendJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码错误"})
		return
	}

	if hashPassword(data.Password, user.Salt) != user.Password {
		sendJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码错误"})
		return
	}

	token := generateToken()
	sessionMu.Lock()
	sessions[token] = &Session{
		Token:     token,
		UserID:    user.ID,
		ExpiresAt: time.Now().Add(24 * time.Hour),
	}
	sessionMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		Path:     "/",
		Expires:  time.Now().Add(24 * time.Hour),
		HttpOnly: true,
	})

	sendJSON(w, http.StatusOK, map[string]interface{}{"id": user.ID, "username": user.Username})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	if s := getSession(r); s != nil {
		sessionMu.Lock()
		delete(sessions, s.Token)
		sessionMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:   "session",
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleMe(w http.ResponseWriter, r *http.Request) {
	s := getSession(r)
	if s == nil {
		sendJSON(w, http.StatusOK, nil)
		return
	}
	var user User
	db.QueryRow("SELECT id, username FROM users WHERE id=?", s.UserID).Scan(&user.ID, &user.Username)
	sendJSON(w, http.StatusOK, user)
}

func handleUsers(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}
	rows, err := db.Query("SELECT id, username FROM users ORDER BY id")
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	var users []User
	for rows.Next() {
		var u User
		rows.Scan(&u.ID, &u.Username)
		users = append(users, u)
	}
	sendJSON(w, http.StatusOK, users)
}

func hasAccess(nodeID, userID int64, needWrite bool) (bool, int64) {
	if nodeID == 0 {
		return true, 0
	}
	var ownerID int64
	var isPublic int
	err := db.QueryRow("SELECT owner_id, is_public FROM nodes WHERE id=?", nodeID).Scan(&ownerID, &isPublic)
	if err != nil {
		return false, 0
	}
	if userID == ownerID {
		return true, ownerID
	}
	if isPublic == 1 && !needWrite {
		return true, ownerID
	}
	var canWrite int
	err = db.QueryRow("SELECT can_write FROM permissions WHERE node_id=? AND user_id=?", nodeID, userID).Scan(&canWrite)
	if err == nil {
		if needWrite {
			return canWrite == 1, ownerID
		}
		return true, ownerID
	}
	return false, ownerID
}

func handleNodes(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}

	if r.Method == http.MethodPost {
		var data struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			ParentID int64  `json:"parent_id"`
			IsPublic bool   `json:"is_public"`
		}
		if err := readJSON(r, &data); err != nil {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if strings.TrimSpace(data.Name) == "" {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "名称不能为空"})
			return
		}
		if data.Type != "folder" && data.Type != "doc" {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "类型错误"})
			return
		}
		if data.ParentID != 0 {
			if ok, _ := hasAccess(data.ParentID, s.UserID, true); !ok {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限在此目录创建"})
				return
			}
		}

		isPublic := 0
		if data.IsPublic {
			isPublic = 1
		}

		tx, err := db.Begin()
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		res, err := tx.Exec(`INSERT INTO nodes (name, type, parent_id, owner_id, is_public) VALUES (?, ?, ?, ?, ?)`,
			data.Name, data.Type, data.ParentID, s.UserID, isPublic)
		if err != nil {
			tx.Rollback()
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		nodeID, _ := res.LastInsertId()

		if data.Type == "doc" {
			res, err = tx.Exec(`INSERT INTO documents (node_id, content, content_plain, version) VALUES (?, '', '', 1)`, nodeID)
			if err != nil {
				tx.Rollback()
				sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			docID, _ := res.LastInsertId()
			tx.Exec(`INSERT INTO versions (doc_id, content, version, user_id, message) VALUES (?, '', 1, ?, '创建文档')`, docID, s.UserID)
			if ftsEnabled {
				tx.Exec(`INSERT INTO docs_fts (title, content_plain, node_id) VALUES (?, '', ?)`, data.Name, nodeID)
			}
		}

		tx.Commit()

		var node Node
		db.QueryRow(`SELECT id, name, type, parent_id, owner_id, is_public, created_at, updated_at FROM nodes WHERE id=?`, nodeID).
			Scan(&node.ID, &node.Name, &node.Type, &node.ParentID, &node.OwnerID, &node.IsPublic, &node.CreatedAt, &node.UpdatedAt)
		sendJSON(w, http.StatusOK, node)
		return
	}

	parentID, _ := strconv.ParseInt(r.URL.Query().Get("parent_id"), 10, 64)
	if parentID != 0 {
		if ok, _ := hasAccess(parentID, s.UserID, false); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限访问此目录"})
			return
		}
	}

	rows, err := db.Query(`
		SELECT n.id, n.name, n.type, n.parent_id, n.owner_id, n.is_public, n.created_at, n.updated_at,
		       u.username
		FROM nodes n
		LEFT JOIN users u ON n.owner_id = u.id
		WHERE n.parent_id = ?
		ORDER BY n.type DESC, n.name
	`, parentID)
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	var nodes []map[string]interface{}
	for rows.Next() {
		var n Node
		var ownerName string
		rows.Scan(&n.ID, &n.Name, &n.Type, &n.ParentID, &n.OwnerID, &n.IsPublic, &n.CreatedAt, &n.UpdatedAt, &ownerName)
		if ok, _ := hasAccess(n.ID, s.UserID, false); !ok {
			continue
		}
		nodes = append(nodes, map[string]interface{}{
			"id":         n.ID,
			"name":       n.Name,
			"type":       n.Type,
			"parent_id":  n.ParentID,
			"owner_id":   n.OwnerID,
			"owner_name": ownerName,
			"is_public":  n.IsPublic,
			"created_at": n.CreatedAt,
			"updated_at": n.UpdatedAt,
		})
	}
	sendJSON(w, http.StatusOK, nodes)
}

func handleNodeByID(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/api/nodes/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if r.Method == http.MethodGet {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) >= 5 && parts[4] == "permissions" {
			if ok, _ := hasAccess(id, s.UserID, true); !ok {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限"})
				return
			}
			rows, err := db.Query(`
				SELECT p.node_id, p.user_id, p.can_write, u.username
				FROM permissions p
				JOIN users u ON p.user_id = u.id
				WHERE p.node_id = ?
			`, id)
			if err != nil {
				sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			defer rows.Close()
			var perms []Permission
			for rows.Next() {
				var p Permission
				rows.Scan(&p.NodeID, &p.UserID, &p.CanWrite, &p.Username)
				perms = append(perms, p)
			}
			sendJSON(w, http.StatusOK, perms)
			return
		}

		if ok, _ := hasAccess(id, s.UserID, false); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限访问"})
			return
		}
		var node Node
		var ownerName string
		db.QueryRow(`
			SELECT n.id, n.name, n.type, n.parent_id, n.owner_id, n.is_public, n.created_at, n.updated_at,
			       u.username
			FROM nodes n
			LEFT JOIN users u ON n.owner_id = u.id
			WHERE n.id=?
		`, id).Scan(&node.ID, &node.Name, &node.Type, &node.ParentID, &node.OwnerID, &node.IsPublic, &node.CreatedAt, &node.UpdatedAt, &ownerName)

		result := map[string]interface{}{
			"id":         node.ID,
			"name":       node.Name,
			"type":       node.Type,
			"parent_id":  node.ParentID,
			"owner_id":   node.OwnerID,
			"owner_name": ownerName,
			"is_public":  node.IsPublic,
			"created_at": node.CreatedAt,
			"updated_at": node.UpdatedAt,
		}
		sendJSON(w, http.StatusOK, result)
		return
	}

	if r.Method == http.MethodPut {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) >= 5 && parts[4] == "permissions" {
			if ok, _ := hasAccess(id, s.UserID, true); !ok {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限"})
				return
			}
			var data struct {
				UserID   int64 `json:"user_id"`
				CanWrite bool  `json:"can_write"`
			}
			if err := readJSON(r, &data); err != nil {
				sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
				return
			}
			canWrite := 0
			if data.CanWrite {
				canWrite = 1
			}
			_, err := db.Exec(`INSERT OR REPLACE INTO permissions (node_id, user_id, can_write) VALUES (?, ?, ?)`,
				id, data.UserID, canWrite)
			if err != nil {
				sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}

		var data struct {
			Name     string `json:"name"`
			IsPublic *bool  `json:"is_public"`
		}
		if err := readJSON(r, &data); err != nil {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if ok, _ := hasAccess(id, s.UserID, true); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限修改"})
			return
		}

		tx, _ := db.Begin()
		if strings.TrimSpace(data.Name) != "" {
			tx.Exec("UPDATE nodes SET name=?, updated_at=CURRENT_TIMESTAMP WHERE id=?", data.Name, id)
			var nodeType string
			db.QueryRow("SELECT type FROM nodes WHERE id=?", id).Scan(&nodeType)
			if nodeType == "doc" && ftsEnabled {
				tx.Exec("UPDATE docs_fts SET title=? WHERE node_id=?", data.Name, id)
			}
		}
		if data.IsPublic != nil {
			isPublic := 0
			if *data.IsPublic {
				isPublic = 1
			}
			tx.Exec("UPDATE nodes SET is_public=?, updated_at=CURRENT_TIMESTAMP WHERE id=?", isPublic, id)
		}
		tx.Commit()

		sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	if r.Method == http.MethodDelete {
		if ok, _ := hasAccess(id, s.UserID, true); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限删除"})
			return
		}
		tx, _ := db.Begin()
		var nodeType string
		tx.QueryRow("SELECT type FROM nodes WHERE id=?", id).Scan(&nodeType)
		if nodeType == "doc" && ftsEnabled {
			tx.Exec("DELETE FROM docs_fts WHERE node_id=?", id)
		}
		_, err := tx.Exec("DELETE FROM nodes WHERE id=?", id)
		if err != nil {
			tx.Rollback()
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		tx.Commit()
		sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	if r.Method == http.MethodPost {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) >= 5 && parts[4] == "permissions" {
			if ok, _ := hasAccess(id, s.UserID, true); !ok {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限"})
				return
			}
			var data struct {
				UserID int64 `json:"user_id"`
			}
			if err := readJSON(r, &data); err != nil {
				sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
				return
			}
			_, err := db.Exec("DELETE FROM permissions WHERE node_id=? AND user_id=?", id, data.UserID)
			if err != nil {
				sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
	}

	sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func handleDocByID(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/docs/")
	parts := strings.Split(idStr, "/")
	nodeID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if r.Method == http.MethodGet {
		if ok, _ := hasAccess(nodeID, s.UserID, false); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限访问"})
			return
		}

		var doc Document
		err := db.QueryRow(`
			SELECT d.id, d.node_id, d.content, d.version
			FROM documents d
			WHERE d.node_id=?
		`, nodeID).Scan(&doc.ID, &doc.NodeID, &doc.Content, &doc.Version)
		if err != nil {
			sendJSON(w, http.StatusNotFound, map[string]string{"error": "文档不存在"})
			return
		}

		var isLocked bool
		var lockUserID int64
		var lockUsername string
		var lockedAt string
		err = db.QueryRow("SELECT l.user_id, l.locked_at, u.username FROM document_locks l LEFT JOIN users u ON l.user_id = u.id WHERE l.doc_id=?", doc.ID).
			Scan(&lockUserID, &lockedAt, &lockUsername)
		if err == nil && lockUserID != 0 && lockUserID != s.UserID {
			lockedAtTime, _ := time.Parse("2006-01-02 15:04:05", lockedAt)
			expireAt := lockedAtTime.Add(10 * time.Minute)
			isLocked = time.Now().Before(expireAt)
			if !isLocked {
				lockUserID = 0
			}
		} else {
			lockUserID = 0
			isLocked = false
		}

		canWrite, _ := hasAccess(nodeID, s.UserID, true)

		result := map[string]interface{}{
			"id":           doc.ID,
			"node_id":      doc.NodeID,
			"content":      doc.Content,
			"version":      doc.Version,
			"is_locked":    isLocked,
			"lock_user_id": lockUserID,
			"lock_user":    lockUsername,
			"can_write":    canWrite,
		}
		sendJSON(w, http.StatusOK, result)
		return
	}

	if r.Method == http.MethodPost {
		if len(parts) >= 2 && parts[1] == "lock" {
			if ok, _ := hasAccess(nodeID, s.UserID, true); !ok {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限编辑此文档"})
				return
			}

			var docID int64
			var currentVersion int
			err := db.QueryRow("SELECT d.id, d.version FROM documents d WHERE d.node_id=?", nodeID).
				Scan(&docID, &currentVersion)
			if err != nil {
				sendJSON(w, http.StatusNotFound, map[string]string{"error": "文档不存在"})
				return
			}

			var existingLockUser int64
			var lockAt string
			err = db.QueryRow("SELECT user_id, locked_at FROM document_locks WHERE doc_id=?", docID).
				Scan(&existingLockUser, &lockAt)

			if err == nil && existingLockUser != 0 && existingLockUser != s.UserID {
				lockedAt, _ := time.Parse("2006-01-02 15:04:05", lockAt)
				expireAt := lockedAt.Add(10 * time.Minute)
				if time.Now().Before(expireAt) {
					var username string
					db.QueryRow("SELECT username FROM users WHERE id=?", existingLockUser).Scan(&username)
					sendJSON(w, http.StatusConflict, map[string]interface{}{
						"error":      "文档正在被编辑",
						"lock_user":  username,
						"lock_until": expireAt.Format("2006-01-02 15:04:05"),
					})
					return
				}
			}

			tx, _ := db.Begin()
			now := time.Now()
			newLockUntil := now.Add(10 * time.Minute)
			_, _ = tx.Exec(`INSERT OR REPLACE INTO document_locks (doc_id, user_id, locked_at) VALUES (?, ?, ?)`,
				docID, s.UserID, now.Format("2006-01-02 15:04:05"))
			_, _ = tx.Exec("UPDATE documents SET lock_user_id=?, lock_until=? WHERE node_id=?",
				s.UserID, newLockUntil.Format("2006-01-02 15:04:05"), nodeID)
			tx.Commit()

			sendJSON(w, http.StatusOK, map[string]interface{}{
				"status":     "ok",
				"version":    currentVersion,
				"lock_until": newLockUntil.Format("2006-01-02 15:04:05"),
			})
			return
		}

		if len(parts) >= 2 && parts[1] == "unlock" {
			var docID int64
			db.QueryRow("SELECT id FROM documents WHERE node_id=?", nodeID).Scan(&docID)
			tx, _ := db.Begin()
			_, _ = tx.Exec("DELETE FROM document_locks WHERE doc_id=? AND user_id=?", docID, s.UserID)
			_, _ = tx.Exec("UPDATE documents SET lock_user_id=0, lock_until=NULL WHERE node_id=? AND lock_user_id=?",
				nodeID, s.UserID)
			tx.Commit()
			sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
	}

	if r.Method == http.MethodPut {
		if ok, _ := hasAccess(nodeID, s.UserID, true); !ok {
			sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限编辑此文档"})
			return
		}

		var data struct {
			Content string `json:"content"`
			Version int    `json:"version"`
			Message string `json:"message"`
		}
		if err := readJSON(r, &data); err != nil {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}

		tx, err := db.Begin()
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		var currentVersion int
		var docID int64
		var lockUserID int64
		err = tx.QueryRow("SELECT id, version, lock_user_id FROM documents WHERE node_id=?", nodeID).
			Scan(&docID, &currentVersion, &lockUserID)
		if err != nil {
			tx.Rollback()
			sendJSON(w, http.StatusNotFound, map[string]string{"error": "文档不存在"})
			return
		}

		if currentVersion != data.Version {
			tx.Rollback()
			sendJSON(w, http.StatusConflict, map[string]interface{}{
				"error":          "版本冲突",
				"current_version": currentVersion,
				"your_version":   data.Version,
			})
			return
		}

		if lockUserID != 0 && lockUserID != s.UserID {
			tx.Rollback()
			sendJSON(w, http.StatusConflict, map[string]string{"error": "文档正在被其他人编辑"})
			return
		}

		newVersion := currentVersion + 1
		plainContent := stripMarkdown(data.Content)
		_, err = tx.Exec("UPDATE documents SET content=?, content_plain=?, version=?, lock_user_id=0, lock_until=NULL WHERE node_id=?",
			data.Content, plainContent, newVersion, nodeID)
		if err != nil {
			tx.Rollback()
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		_, _ = tx.Exec("DELETE FROM document_locks WHERE doc_id=?", docID)

		msg := data.Message
		if msg == "" {
			msg = "更新文档"
		}
		_, err = tx.Exec(`INSERT INTO versions (doc_id, content, version, user_id, message) VALUES (?, ?, ?, ?, ?)`,
			docID, data.Content, newVersion, s.UserID, msg)
		if err != nil {
			tx.Rollback()
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		var nodeName string
		db.QueryRow("SELECT name FROM nodes WHERE id=?", nodeID).Scan(&nodeName)
		if ftsEnabled {
			tx.Exec("UPDATE docs_fts SET title=?, content_plain=? WHERE node_id=?", nodeName, plainContent, nodeID)
		}

		tx.Exec("UPDATE nodes SET updated_at=CURRENT_TIMESTAMP WHERE id=?", nodeID)

		tx.Commit()

		sendJSON(w, http.StatusOK, map[string]interface{}{
			"status":  "ok",
			"version": newVersion,
		})
		return
	}

	sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func handleVersions(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/versions/")
	parts := strings.Split(idStr, "/")
	nodeID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if ok, _ := hasAccess(nodeID, s.UserID, false); !ok {
		sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限访问"})
		return
	}

	if r.Method == http.MethodGet {
		if len(parts) >= 2 {
			versionID, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid version id"})
				return
			}
			var v Version
			var username string
			err = db.QueryRow(`
				SELECT v.id, v.doc_id, v.content, v.version, v.user_id, v.message, v.created_at,
				       u.username
				FROM versions v
				JOIN users u ON v.user_id = u.id
				WHERE v.id=?
			`, versionID).Scan(&v.ID, &v.DocID, &v.Content, &v.Version, &v.UserID, &v.Message, &v.CreatedAt, &username)
			if err != nil {
				sendJSON(w, http.StatusNotFound, map[string]string{"error": "版本不存在"})
				return
			}
			v.Username = username
			sendJSON(w, http.StatusOK, v)
			return
		}

		var docID int64
		db.QueryRow("SELECT id FROM documents WHERE node_id=?", nodeID).Scan(&docID)

		rows, err := db.Query(`
			SELECT v.id, v.doc_id, v.content, v.version, v.user_id, v.message, v.created_at,
			       u.username
			FROM versions v
			JOIN users u ON v.user_id = u.id
			WHERE v.doc_id=?
			ORDER BY v.version DESC
		`, docID)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()

		var versions []Version
		for rows.Next() {
			var v Version
			rows.Scan(&v.ID, &v.DocID, &v.Content, &v.Version, &v.UserID, &v.Message, &v.CreatedAt, &v.Username)
			versions = append(versions, v)
		}
		sendJSON(w, http.StatusOK, versions)
		return
	}

	sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func handleRollback(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}
	if r.Method != http.MethodPost {
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/rollback/")
	parts := strings.Split(idStr, "/")
	nodeID, _ := strconv.ParseInt(parts[0], 10, 64)
	versionID, _ := strconv.ParseInt(parts[1], 10, 64)

	if ok, _ := hasAccess(nodeID, s.UserID, true); !ok {
		sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限"})
		return
	}

	var content string
	var vVersion int
	err := db.QueryRow("SELECT content, version FROM versions WHERE id=?", versionID).Scan(&content, &vVersion)
	if err != nil {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "版本不存在"})
		return
	}

	tx, _ := db.Begin()
	var docID int64
	var currentVersion int
	tx.QueryRow("SELECT id, version FROM documents WHERE node_id=?", nodeID).Scan(&docID, &currentVersion)

	newVersion := currentVersion + 1
	plainContent := stripMarkdown(content)
	tx.Exec("UPDATE documents SET content=?, content_plain=?, version=?, lock_user_id=0, lock_until=NULL WHERE node_id=?",
		content, plainContent, newVersion, nodeID)
	_, _ = tx.Exec("DELETE FROM document_locks WHERE doc_id=?", docID)
	tx.Exec(`INSERT INTO versions (doc_id, content, version, user_id, message) VALUES (?, ?, ?, ?, ?)`,
		docID, content, newVersion, s.UserID, fmt.Sprintf("回滚到版本 %d", vVersion))

	var nodeName string
	db.QueryRow("SELECT name FROM nodes WHERE id=?", nodeID).Scan(&nodeName)
	if ftsEnabled {
		tx.Exec("UPDATE docs_fts SET title=?, content_plain=? WHERE node_id=?", nodeName, plainContent, nodeID)
	}
	tx.Exec("UPDATE nodes SET updated_at=CURRENT_TIMESTAMP WHERE id=?", nodeID)

	tx.Commit()

	sendJSON(w, http.StatusOK, map[string]interface{}{
		"status":  "ok",
		"version": newVersion,
	})
}

func handleComments(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/comments/")
	parts := strings.Split(idStr, "/")
	nodeID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}

	if ok, _ := hasAccess(nodeID, s.UserID, false); !ok {
		sendJSON(w, http.StatusForbidden, map[string]string{"error": "无权限访问"})
		return
	}

	var docID int64
	db.QueryRow("SELECT id FROM documents WHERE node_id=?", nodeID).Scan(&docID)

	if r.Method == http.MethodGet {
		rows, err := db.Query(`
			SELECT c.id, c.doc_id, c.user_id, c.content, c.parent_id, c.created_at, u.username
			FROM comments c
			JOIN users u ON c.user_id = u.id
			WHERE c.doc_id=?
			ORDER BY c.created_at DESC
		`, docID)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()

		commentsMap := make(map[int64]*Comment)
		var rootComments []Comment

		for rows.Next() {
			var c Comment
			rows.Scan(&c.ID, &c.DocID, &c.UserID, &c.Content, &c.ParentID, &c.CreatedAt, &c.Username)
			if c.ParentID == 0 {
				rootComments = append(rootComments, c)
				commentsMap[c.ID] = &rootComments[len(rootComments)-1]
			} else {
				if parent, ok := commentsMap[c.ParentID]; ok {
					parent.Replies = append(parent.Replies, c)
				}
			}
		}
		sendJSON(w, http.StatusOK, rootComments)
		return
	}

	if r.Method == http.MethodPost {
		if len(parts) >= 2 && parts[1] == "delete" {
			commentID, _ := strconv.ParseInt(parts[2], 10, 64)
			var userID int64
			db.QueryRow("SELECT user_id FROM comments WHERE id=?", commentID).Scan(&userID)
			if userID != s.UserID {
				sendJSON(w, http.StatusForbidden, map[string]string{"error": "只能删除自己的评论"})
				return
			}
			db.Exec("DELETE FROM comments WHERE id=? OR parent_id=?", commentID, commentID)
			sendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}

		var data struct {
			Content  string `json:"content"`
			ParentID int64  `json:"parent_id"`
		}
		if err := readJSON(r, &data); err != nil {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if strings.TrimSpace(data.Content) == "" {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "评论内容不能为空"})
			return
		}

		res, err := db.Exec(`INSERT INTO comments (doc_id, user_id, content, parent_id) VALUES (?, ?, ?, ?)`,
			docID, s.UserID, data.Content, data.ParentID)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		commentID, _ := res.LastInsertId()

		var c Comment
		var username string
		db.QueryRow(`
			SELECT c.id, c.doc_id, c.user_id, c.content, c.parent_id, c.created_at, u.username
			FROM comments c
			JOIN users u ON c.user_id = u.id
			WHERE c.id=?
		`, commentID).Scan(&c.ID, &c.DocID, &c.UserID, &c.Content, &c.ParentID, &c.CreatedAt, &username)
		c.Username = username

		sendJSON(w, http.StatusOK, c)
		return
	}

	sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
}

func handleSearch(w http.ResponseWriter, r *http.Request) {
	s := requireAuth(w, r)
	if s == nil {
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		sendJSON(w, http.StatusOK, []interface{}{})
		return
	}

	var rows *sql.Rows
	var err error
	query := "%" + q + "%"

	if ftsEnabled {
		rows, err = db.Query(`
			SELECT f.node_id, n.name, n.owner_id, n.is_public, snippet(docs_fts, 0, '<mark>', '</mark>', '...', 20),
			       snippet(docs_fts, 1, '<mark>', '</mark>', '...', 30)
			FROM docs_fts f
			JOIN nodes n ON f.node_id = n.id
			WHERE docs_fts MATCH ?
			ORDER BY rank
			LIMIT 50
		`, q)
	}
	if !ftsEnabled || err != nil {
		rows, err = db.Query(`
			SELECT n.id, n.name, n.owner_id, n.is_public, n.name as t, substr(d.content_plain, 1, 200)
			FROM nodes n
			JOIN documents d ON n.id = d.node_id
			WHERE n.name LIKE ? OR d.content_plain LIKE ?
			LIMIT 50
		`, query, query)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	defer rows.Close()

	var results []map[string]interface{}
	for rows.Next() {
		var nodeID int64
		var name string
		var ownerID int64
		var isPublic int
		var titleSnippet, contentSnippet string
		rows.Scan(&nodeID, &name, &ownerID, &isPublic, &titleSnippet, &contentSnippet)
		if ok, _ := hasAccess(nodeID, s.UserID, false); !ok {
			continue
		}
		var ownerName string
		db.QueryRow("SELECT username FROM users WHERE id=?", ownerID).Scan(&ownerName)
		results = append(results, map[string]interface{}{
			"node_id":          nodeID,
			"name":             name,
			"title_snippet":    titleSnippet,
			"content_snippet":  contentSnippet,
			"owner_id":         ownerID,
			"owner_name":       ownerName,
			"is_public":        isPublic == 1,
		})
	}
	sendJSON(w, http.StatusOK, results)
}
