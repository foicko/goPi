// Package server 是 agent 的 HTTP 适配器：命令走 POST，事件通过 SSE 推送。它只认识 protocol.Runner，
// 不认识 agent 包的任何类型，所以 agent 换了实现，这里不用改。
//
//	GET  /api/info                    模型、工作目录等（界面顶部显示）
//	GET  /api/settings                当前设置（不含 API key 本身）
//	PUT  /api/settings                修改设置，对之后发出的消息生效
//	GET  /api/auth?token=…            用启动 token 换 cookie，然后跳转到首页
//	POST /api/sessions                新建会话
//	GET  /api/sessions                会话列表
//	GET  /api/sessions/{id}           会话摘要（是否在运行、最后一个事件的编号）
//	POST /api/sessions/{id}/prompt    发送用户消息（不等运行结束，202）
//	POST /api/sessions/{id}/abort     中断
//	POST /api/sessions/{id}/approve   工具审批（once / always / deny）
//	GET  /api/sessions/{id}/events    SSE 事件流，支持 Last-Event-ID 补发
//	其他路径                           前端静态文件（找不到的路径回退到 index.html）
//
// 文件：server.go（路由和处理函数）、session.go（会话运行时）、sse.go（事件流）、
// security.go（Host / Origin / token 检查）、static.go（静态文件）。
//
// pi 没有 Web 服务；它给非终端前端的是 RPC 模式（modes/rpc/rpc-mode.ts：stdin 收 JSONL 命令、stdout 输出 JSONL 事件）。
// 命令的语义对齐 RPC 模式，传输换成 HTTP + SSE，设计依据见 awesome-learning/webui-design.md。
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"

	"gopi/config"
	"gopi/protocol"
)

// Options 是创建 Server 的参数。
type Options struct {
	// NewRunner 为每个新会话创建一个 agent。
	NewRunner func() (protocol.Runner, error)
	// NeedsApproval 决定哪些工具执行前要问用户；nil 表示都要问。
	NeedsApproval func(toolName string) bool
	// Token 是启动时生成的随机 token，每个 API 请求都要带上（cookie 或请求头）。为空时自动生成。
	Token string
	// Addr 是监听地址（例如 127.0.0.1:8787），用来校验 Host 和 Origin。
	Addr string
	// DevOrigins 是额外允许的 Origin，例如 Vite 开发服务器 http://localhost:5173。
	DevOrigins []string
	// Static 是前端的构建产物（web.Dist）；nil 时不提供静态文件。
	Static fs.FS
	// Info 返回 GET /api/info 的响应（模型名、工作目录……）。每次请求都调用，所以改了设置之后显示的是新模型。
	Info func() map[string]any
	// Settings 是设置的存储（*config.Store 满足这个接口）；nil 时设置接口返回 404。
	Settings SettingsStore
}

// SettingsStore 是 server 对设置的全部要求：读出给浏览器看的版本，校验并应用一次修改。
// 写成接口，测试里可以换成别的实现，server 也不用关心设置存在哪里。
type SettingsStore interface {
	Public() config.Public
	Apply(config.Update) error
}

// Server 管理所有会话，提供 HTTP 接口。
type Server struct {
	opts Options

	mu       sync.Mutex
	sessions map[string]*Session
	order    []string // 创建顺序，列表按它返回
}

// New 创建 Server。
func New(o Options) *Server {
	if o.Token == "" {
		o.Token = randomHex(16)
	}
	return &Server{opts: o, sessions: map[string]*Session{}}
}

// Token 返回启动 token（打印给用户的网址里要带上它）。
func (s *Server) Token() string { return s.opts.Token }

// Handler 返回完整的 http.Handler：路由外面套上安全检查。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Go 1.22 起，ServeMux 的模式可以写方法和路径参数：{id} 用 r.PathValue("id") 取。
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/auth", s.handleAuth)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("POST /api/sessions", s.handleCreate)
	mux.HandleFunc("GET /api/sessions", s.handleList)
	mux.HandleFunc("GET /api/sessions/{id}", s.withSession(s.handleGet))
	mux.HandleFunc("POST /api/sessions/{id}/prompt", s.withSession(s.handlePrompt))
	mux.HandleFunc("POST /api/sessions/{id}/abort", s.withSession(s.handleAbort))
	mux.HandleFunc("POST /api/sessions/{id}/approve", s.withSession(s.handleApprove))
	mux.HandleFunc("GET /api/sessions/{id}/events", s.withSession(s.handleEvents))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, http.StatusNotFound, "no such API") })
	if s.opts.Static != nil {
		mux.Handle("/", staticHandler(s.opts.Static))
	}
	return s.secure(mux)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{}
	if s.opts.Info != nil {
		info = s.opts.Info()
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if s.opts.Settings == nil {
		writeError(w, http.StatusNotFound, "settings are not available")
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Settings.Public())
}

// handlePutSettings 应用设置页面的修改，成功时返回修改后的设置（同样不含 key）。
// 正在运行的会话不受影响：设置在每次运行开始时读取，所以改动从下一条消息起生效。
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if s.opts.Settings == nil {
		writeError(w, http.StatusNotFound, "settings are not available")
		return
	}
	var u config.Update
	if !readJSON(w, r, &u) {
		return
	}
	if err := s.opts.Settings.Apply(u); err != nil {
		// 绝大多数是校验失败（字段不合法），错误信息直接显示在设置页面上。
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Settings.Public())
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	runner, err := s.opts.NewRunner()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess := newSession(randomHex(8), runner, s.opts.NeedsApproval)
	s.mu.Lock()
	s.sessions[sess.ID] = sess
	s.order = append(s.order, sess.ID)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, sess.Info())
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ids := slices.Clone(s.order)
	s.mu.Unlock()
	list := make([]SessionInfo, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- { // 最新的在前
		list = append(list, s.session(ids[i]).Info())
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) session(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

// withSession 找到路径里的会话，找不到时返回 404。
func (s *Server) withSession(h func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.session(r.PathValue("id"))
		if sess == nil {
			writeError(w, http.StatusNotFound, "no such session")
			return
		}
		h(w, r, sess)
	}
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, sess *Session) {
	writeJSON(w, http.StatusOK, sess.Info())
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is empty")
		return
	}
	if err := sess.Prompt(body.Text); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	// 202 Accepted：已经开始，但还没做完。结果通过事件流送达（和 pi 的 RPC 模式一样，prompt 不等运行结束）。
	writeJSON(w, http.StatusAccepted, sess.Info())
}

func (s *Server) handleAbort(w http.ResponseWriter, r *http.Request, sess *Session) {
	sess.Abort()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		ToolCallID string            `json:"toolCallId"`
		Decision   protocol.Decision `json:"decision"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := sess.Resolve(body.ToolCallID, body.Decision); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errNoPending) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readJSON 读请求体里的 JSON（最多 1 MiB）。失败时已经写好了 400 响应，返回 false。
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// randomHex 返回 n 个随机字节的十六进制。用 crypto/rand：token 必须不可预测。
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // 系统随机数源不可用，没法安全地继续
	}
	return hex.EncodeToString(b)
}
