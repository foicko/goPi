// Package server 是 agent 的 HTTP 适配器：命令走 POST，事件通过 SSE 推送。它只认识 protocol.Runner，
// 不认识 agent 包的任何类型，所以 agent 换了实现，这里不用改。
//
//	GET  /api/info                    模型、工作目录等（界面顶部显示）
//	GET  /api/settings                当前设置：模型服务商和它们的模型、默认模型（不含 API key 本身）
//	PUT  /api/settings                修改默认模型和思考强度
//	PUT  /api/settings/providers/{id} 新建或修改一个模型服务商
//	DELETE /api/settings/providers/{id} 删除一个模型服务商
//	POST /api/settings/discover-models 从服务商的接口获取模型列表（GET /v1/models 或 /models）
//	GET  /api/auth?token=…            用启动 token 换 cookie，然后跳转到首页
//	POST /api/sessions                新建会话
//	GET  /api/sessions                会话列表：这次启动后打开过的，加上保存在磁盘上的（最近活动的在前）
//	GET  /api/sessions/{id}           会话摘要（是否在运行、最后一个事件的编号）；保存过的会话第一次访问时从磁盘打开
//	POST /api/sessions/{id}/prompt    发送用户消息（不等运行结束，202）；{text, images?: [{data, mimeType}]}
//	POST /api/sessions/{id}/steer     运行中插话（当前回合结束后送进对话）；没在运行时等于 prompt
//	POST /api/sessions/{id}/follow_up 运行中追加（agent 本来要停下时送进对话）；没在运行时等于 prompt
//	POST /api/sessions/{id}/clear_queue 清空插话和追加的队列，返回清掉的文字
//	POST /api/sessions/{id}/abort_retry 取消正在等待的自动重试
//	POST /api/sessions/{id}/abort     中断
//	POST /api/sessions/{id}/approve   工具审批（once / always / deny）
//	POST /api/sessions/{id}/compact   手动压缩上下文（不等结束，202）
//	POST /api/sessions/{id}/branch    从某条用户消息重新开始，返回那条消息的文字
//	POST /api/sessions/{id}/model     这个会话改用别的模型或思考强度（下一条消息起生效）
//	POST /api/sessions/{id}/name      给会话起名字（会话列表的标题）
//	POST /api/sessions/{id}/fork      从某条用户消息分出一个新会话；{"clone": true} 复制整个会话
//	GET  /api/sessions/{id}/stats     会话统计：消息数、工具调用数、token 用量、上下文大小
//	GET  /api/sessions/{id}/commands  可用的斜杠命令（提示词模板和技能）
//	GET  /api/sessions/{id}/export    把会话导出成一个独立的 HTML 文件（下载）
//	GET  /api/sessions/{id}/events    SSE 事件流，支持 Last-Event-ID 补发
//	其他路径                           前端静态文件（找不到的路径回退到 index.html）
//
// 文件：server.go（路由和处理函数）、session.go（会话运行时）、store.go（会话从哪里来）、sse.go（事件流）、
// security.go（Host / Origin / token 检查）、static.go（静态文件）。
//
// pi 没有 Web 服务；它给非终端前端的是 RPC 模式（modes/rpc/rpc-mode.ts：stdin 收 JSONL 命令、stdout 输出 JSONL 事件）。
// 命令的语义对齐 RPC 模式，传输换成 HTTP + SSE，设计依据见 awesome-learning/webui-design.md。
package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"gopi/ai"
	"gopi/config"
	"gopi/protocol"
)

// Options 是创建 Server 的参数。
type Options struct {
	// Store 是会话的来源：新建、打开保存过的、列出保存过的。nil 时会话只在内存里，用 NewRunner 创建。
	Store SessionStore
	// NewRunner 为每个新会话创建一个 agent（只在 Store 为 nil 时使用）。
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
	// DiscoverModels 去服务商的接口上查模型列表；nil 时那个接口返回 501。
	DiscoverModels func(ctx context.Context, req DiscoverRequest) ([]config.Model, error)
	// SystemPrompts 返回 system-prompts/ 目录里可选的系统提示词 MD 列表；nil 时接口返回 501。
	SystemPrompts func() SystemPromptsResponse
	// ListFiles 列出工作目录（或其子目录）里的文件与文件夹；nil 时接口返回 501。
	ListFiles func(relPath string) (FilesResponse, error)
	// MaxCachedSessions 是持久化模式下内存中最多缓存的会话数（<= 0 时默认 64）；超出时按 LRU 卸载空闲且无订阅者的会话。
	MaxCachedSessions int
}

// FileEntry 是工作目录浏览器里的一项（文件或文件夹）。
type FileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size,omitempty"`
}

// FilesResponse 是 GET /api/files 的响应。
type FilesResponse struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

// SystemPromptPreset 是 GET /api/system-prompts 返回的单个系统提示词 MD 文件信息。
type SystemPromptPreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	Content     string `json:"content"`
	FilePath    string `json:"filePath"`
	Source      string `json:"source"`
}

// SystemPromptsResponse 是 GET /api/system-prompts 的响应。
type SystemPromptsResponse struct {
	Active     string               `json:"active"`
	Overridden bool                 `json:"overridden,omitempty"`
	Dirs       []string             `json:"dirs"`
	Presets    []SystemPromptPreset `json:"presets"`
}

const defaultMaxCachedSessions = 64

// SettingsStore 是 server 对设置的全部要求：读出给浏览器看的版本，校验并应用修改。
// 写成接口，测试里可以换成别的实现，server 也不用关心设置存在哪里。
type SettingsStore interface {
	Public() config.Public
	SetDefaults(config.DefaultsUpdate) error
	PutProvider(id string, u config.ProviderUpdate) error
	DeleteProvider(id string) error
}

// DiscoverRequest 是"从接口获取模型列表"的参数：表单里当前的协议、地址，以及新填的 key
// （没填时用 ProviderID 这个服务商已经保存的 key）。
type DiscoverRequest struct {
	ProviderID string `json:"providerId"`
	API        string `json:"api"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
}

// Server 管理所有会话，提供 HTTP 接口。
type Server struct {
	opts  Options
	store SessionStore
	// epoch 是这次启动的随机标识，写在 SSE 的 id 里（"epoch-编号"）。服务重启后事件从 1 重新编号，
	// 浏览器带着上一次启动的 Last-Event-ID 重连时，epoch 对不上，就从头补发，而不是把新的事件当成已经收到过的。
	epoch string

	mu           sync.Mutex
	sessions     map[string]*Session // 这次启动后打开过的会话
	lastAccess   map[string]int64    // LRU 序号，用于持久化模式下卸载空闲会话
	accessSeq    int64
	sessionGates map[string]*sessionGate
}

// New 创建 Server。
func New(o Options) *Server {
	if o.Token == "" {
		o.Token = randomHex(16)
	}
	if o.MaxCachedSessions <= 0 {
		o.MaxCachedSessions = defaultMaxCachedSessions
	}
	store := o.Store
	if store == nil {
		store = memoryStore{newRunner: o.NewRunner}
	}
	return &Server{opts: o, store: store, epoch: randomHex(4), sessions: map[string]*Session{}, lastAccess: map[string]int64{}, sessionGates: map[string]*sessionGate{}}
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
	mux.HandleFunc("PUT /api/settings/providers/{pid}", s.handlePutProvider)
	mux.HandleFunc("DELETE /api/settings/providers/{pid}", s.handleDeleteProvider)
	mux.HandleFunc("POST /api/settings/discover-models", s.handleDiscoverModels)
	mux.HandleFunc("GET /api/system-prompts", s.handleSystemPrompts)
	mux.HandleFunc("GET /api/files", s.handleListFiles)
	mux.HandleFunc("POST /api/sessions", s.handleCreate)
	mux.HandleFunc("GET /api/sessions", s.handleList)
	mux.HandleFunc("GET /api/sessions/{id}", s.withSession(s.handleGet))
	mux.HandleFunc("DELETE /api/sessions/{id}", s.handleDeleteSession)
	mux.HandleFunc("POST /api/sessions/{id}/prompt", s.withSession(s.handlePrompt))
	mux.HandleFunc("POST /api/sessions/{id}/steer", s.handleQueue(false))
	mux.HandleFunc("POST /api/sessions/{id}/follow_up", s.handleQueue(true))
	mux.HandleFunc("POST /api/sessions/{id}/abort", s.withSession(s.handleAbort))
	mux.HandleFunc("POST /api/sessions/{id}/approve", s.withSession(s.handleApprove))
	mux.HandleFunc("POST /api/sessions/{id}/compact", s.withSession(s.handleCompact))
	mux.HandleFunc("POST /api/sessions/{id}/branch", s.withSession(s.handleBranch))
	mux.HandleFunc("POST /api/sessions/{id}/reload_context", s.withSession(s.handleReloadContext))
	mux.HandleFunc("POST /api/sessions/{id}/model", s.withSession(s.handleSelectModel))
	mux.HandleFunc("POST /api/sessions/{id}/clear_queue", s.withSession(s.handleClearQueue))
	mux.HandleFunc("POST /api/sessions/{id}/abort_retry", s.withSession(s.handleAbortRetry))
	mux.HandleFunc("POST /api/sessions/{id}/name", s.withSession(s.handleName))
	mux.HandleFunc("POST /api/sessions/{id}/archive", s.withSession(s.handleArchive))
	mux.HandleFunc("POST /api/sessions/{id}/fork", s.withSession(s.handleFork))
	mux.HandleFunc("GET /api/sessions/{id}/stats", s.withSession(s.handleStats))
	mux.HandleFunc("GET /api/sessions/{id}/commands", s.withSession(s.handleCommands))
	mux.HandleFunc("GET /api/sessions/{id}/export", s.withSession(s.handleExport))
	mux.HandleFunc("GET /api/sessions/{id}/events", s.handleEvents)
	mux.HandleFunc("GET /api/sessions/{id}/history", s.withSession(s.handleHistory))
	mux.HandleFunc("GET /api/sessions/{id}/history/images/{entry}/{part}", s.withSession(s.handleHistoryImage))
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

// handlePutSettings 修改默认模型和思考强度，成功时返回修改后的设置（同样不含 key）。
// 正在运行的会话不受影响：设置在每次运行开始时读取，所以改动从下一条消息起生效。
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var u config.DefaultsUpdate
	s.applySettings(w, r, &u, func(st SettingsStore) error { return st.SetDefaults(u) })
}

// handlePutProvider 新建或整个替换一个服务商（请求体是 config.ProviderUpdate）。
func (s *Server) handlePutProvider(w http.ResponseWriter, r *http.Request) {
	var u config.ProviderUpdate
	id := r.PathValue("pid")
	s.applySettings(w, r, &u, func(st SettingsStore) error { return st.PutProvider(id, u) })
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("pid")
	s.applySettings(w, r, nil, func(st SettingsStore) error { return st.DeleteProvider(id) })
}

// applySettings 读请求体（body 为 nil 时不读），做修改，返回修改后的设置。
// 失败绝大多数是校验不通过（字段不合法），错误信息直接显示在设置页面上，所以是 400。
func (s *Server) applySettings(w http.ResponseWriter, r *http.Request, body any, apply func(SettingsStore) error) {
	if s.opts.Settings == nil {
		writeError(w, http.StatusNotFound, "settings are not available")
		return
	}
	if body != nil && !readJSON(w, r, body) {
		return
	}
	if err := apply(s.opts.Settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Settings.Public())
}

// handleDiscoverModels：{providerId, api, baseUrl, apiKey} → {"models": [...]}。请求是服务端发的
// （浏览器直接请求别的域名会被 CORS 拦下，而且 key 不该经过页面脚本以外的地方）。最多等 20 秒。
func (s *Server) handleDiscoverModels(w http.ResponseWriter, r *http.Request) {
	if s.opts.DiscoverModels == nil {
		writeError(w, http.StatusNotImplemented, "model discovery is not available")
		return
	}
	var req DiscoverRequest
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := s.opts.DiscoverModels(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleSystemPrompts(w http.ResponseWriter, r *http.Request) {
	if s.opts.SystemPrompts == nil {
		writeError(w, http.StatusNotImplemented, "system prompts listing is not available")
		return
	}
	writeJSON(w, http.StatusOK, s.opts.SystemPrompts())
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	if s.opts.ListFiles == nil {
		writeError(w, http.StatusNotImplemented, "workspace files listing is not available")
		return
	}
	res, err := s.opts.ListFiles(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleSelectModel：{provider, model, thinkingLevel, persist} → 会话摘要（里面有新的 model）。
// runner 不支持换模型（例如演示模式的假模型）时 501。
func (s *Server) handleSelectModel(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		protocol.ModelChoice
		Persist bool `json:"persist"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := sess.SelectModel(body.ModelChoice, body.Persist); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errNotSupported) {
			status = http.StatusNotImplemented
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess.Info())
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess := newSession(st, s.opts.NeedsApproval, false)
	s.mu.Lock()
	s.putSessionLocked(sess)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, sess.Info())
}

// handleList 合并两种会话：这次启动后打开过的（信息最新，可能正在运行），和磁盘上保存的、还没打开的。
// 最近活动的在前。
func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	open := make([]*Session, 0, len(s.sessions))
	resident := make(map[string]struct{}, len(s.sessions))
	for _, sess := range s.sessions {
		open = append(open, sess)
		resident[sess.ID] = struct{}{}
	}
	s.mu.Unlock()

	var stored []StoredInfo
	var err error
	if indexed, ok := s.store.(NonresidentSessionLister); ok {
		stored, err = indexed.ListNonresident(r.Context(), resident)
	} else {
		stored, err = s.store.List()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	list := make([]SessionInfo, 0, len(open)+len(stored))
	for _, sess := range open {
		list = append(list, sess.Info())
	}
	for _, st := range stored {
		if _, exists := resident[st.ID]; !exists {
			list = append(list, SessionInfo{ID: st.ID, Title: st.Title, Archived: st.Archived, CreatedAt: st.CreatedAt.UnixMilli(), UpdatedAt: st.UpdatedAt.UnixMilli()})
		}
	}
	// 最近活动的在前；同时创建的（测试里常见）再按创建时间、id 排，保证顺序稳定。
	slices.SortFunc(list, func(a, b SessionInfo) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(b.CreatedAt, a.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	writeJSON(w, http.StatusOK, list)
}

// session 找到 id 对应的会话：已经打开的直接返回；否则让 store 从磁盘打开（第一次访问时才读文件）。
// 找不到返回 nil。
//
// 调用方持有该会话的 gate，以免同时打开两个 runner 或在打开时删除。
func (s *Server) session(id string) (*Session, error) {
	s.mu.Lock()
	if sess := s.sessions[id]; sess != nil {
		s.touchLocked(id)
		s.mu.Unlock()
		return sess, nil
	}
	s.mu.Unlock()
	start := time.Now()
	st, err := s.store.Open(id)
	if !errors.Is(err, ErrSessionNotFound) {
		defer func() {
			slog.Info("session cold open", "session_id", id, "duration_ms", time.Since(start).Milliseconds(), "loaded", err == nil)
		}()
	}
	if errors.Is(err, ErrSessionNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now()
	}
	sess := newSession(st, s.opts.NeedsApproval, true)
	s.mu.Lock()
	s.putSessionLocked(sess)
	s.mu.Unlock()
	return sess, nil
}

func (s *Server) touchLocked(id string) {
	s.accessSeq++
	s.lastAccess[id] = s.accessSeq
}

func (s *Server) putSessionLocked(sess *Session) {
	s.sessions[sess.ID] = sess
	s.touchLocked(sess.ID)
	s.evictIdleLocked(sess.ID)
}

// evictIdleLocked 在有持久化 SessionStore 时，把超出上限的最久未访问的空闲会话从内存卸载（下次访问按需再 Open）。
func (s *Server) evictIdleLocked(keepID string) {
	if s.opts.Store == nil {
		return
	}
	for len(s.sessions) > s.opts.MaxCachedSessions {
		var victimID string
		var oldest int64
		for id, sess := range s.sessions {
			if id == keepID || s.sessionGates[id] != nil || !sess.evictable() {
				continue
			}
			seq := s.lastAccess[id]
			if victimID == "" || seq < oldest {
				victimID = id
				oldest = seq
			}
		}
		if victimID == "" {
			return
		}
		delete(s.sessions, victimID)
		delete(s.lastAccess, victimID)
	}
}

// withSession 找到路径里的会话，找不到时返回 404。
func (s *Server) withSession(h func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lease := s.acquireSession(r.PathValue("id"))
		defer lease.release()
		sess := s.requestSession(w, lease.id)
		if sess == nil {
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			lease.unlock()
		}
		h(w, r, sess)
	}
}

func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Archived bool `json:"archived"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := sess.SetArchived(body.Archived); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess.Info())
}

// handleDeleteSession 删除会话：运行中返回 409；从持久化 store 与内存缓存里移除，断开订阅者。
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	start := time.Now()
	status := http.StatusNoContent
	defer func() {
		slog.Info("session delete", "session_id", id, "duration_ms", time.Since(start).Milliseconds(), "status", status)
	}()
	lease := s.acquireSession(id)
	defer lease.release()
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess != nil && sess.Running() {
		status = http.StatusConflict
		writeError(w, status, errRunning.Error())
		return
	}
	if del, ok := s.store.(SessionDeleter); ok {
		if err := del.Delete(id); err != nil {
			status = http.StatusInternalServerError
			writeError(w, status, err.Error())
			return
		}
	} else if sess == nil {
		status = http.StatusNotFound
		writeError(w, status, "no such session")
		return
	}
	if sess != nil {
		s.mu.Lock()
		delete(s.sessions, id)
		delete(s.lastAccess, id)
		s.mu.Unlock()
		sess.CloseSubscribers()
	}
	w.WriteHeader(status)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, sess *Session) {
	writeJSON(w, http.StatusOK, sess.Info())
}

// messageBody 是 prompt / steer / follow_up 的请求体：文字和可选的图片（base64）。
type messageBody struct {
	Text   string            `json:"text"`
	Images []ai.ImageContent `json:"images"`
}

// maxImages 是一条消息最多带几张图片；maxMessageBody 是带图片的请求体上限（浏览器把原图编码成 base64 发过来，
// 缩放在服务端做，所以要比普通请求大得多）。
const (
	maxImages      = 20
	maxMessageBody = 64 << 20
)

// readMessage 读 messageBody 并校验：文字和图片不能都没有；图片要有数据，类型是 image/*。失败时已经写好了 400。
func readMessage(w http.ResponseWriter, r *http.Request) (messageBody, bool) {
	var body messageBody
	r.Body = http.MaxBytesReader(w, r.Body, maxMessageBody)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return body, false
	}
	if strings.TrimSpace(body.Text) == "" && len(body.Images) == 0 {
		writeError(w, http.StatusBadRequest, "text is empty")
		return body, false
	}
	if len(body.Images) > maxImages {
		writeError(w, http.StatusBadRequest, "too many images")
		return body, false
	}
	for _, img := range body.Images {
		if img.Data == "" || !strings.HasPrefix(img.MimeType, "image/") {
			writeError(w, http.StatusBadRequest, "each image needs data and an image/* mimeType")
			return body, false
		}
	}
	return body, true
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request, sess *Session) {
	body, ok := readMessage(w, r)
	if !ok {
		return
	}
	if err := sess.Prompt(body.Text, body.Images); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	// 202 Accepted：已经开始，但还没做完。结果通过事件流送达（和 pi 的 RPC 模式一样，prompt 不等运行结束）。
	writeJSON(w, http.StatusAccepted, sess.Info())
}

// handleQueue：{"text": …} → 202 {"queued": true}（进了队列）或 {"queued": false}（没在运行，当作 prompt 开始了一次运行）。
func (s *Server) handleQueue(followUp bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readMessage(w, r)
		if !ok {
			return
		}
		lease := s.acquireSession(r.PathValue("id"))
		defer lease.release()
		sess := s.requestSession(w, lease.id)
		if sess == nil {
			return
		}
		queued, err := sess.queue(followUp, body.Text, body.Images, func(done <-chan struct{}) error {
			return lease.waitForRun(r.Context(), sess, done)
		})
		if errors.Is(err, ErrSessionNotFound) {
			writeError(w, http.StatusNotFound, "no such session")
			return
		}
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": queued, "session": sess.Info()})
	}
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

func (s *Server) handleCompact(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Instructions string `json:"instructions"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &body) {
		return
	}
	if err := sess.Compact(body.Instructions); err != nil {
		status := http.StatusConflict
		if errors.Is(err, errNotSupported) {
			status = http.StatusNotImplemented
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, sess.Info())
}

// handleReloadContext：重新读取 AGENTS.md / CLAUDE.md → {"contextFiles": [...]}。运行中 409，runner 不支持 501。
func (s *Server) handleReloadContext(w http.ResponseWriter, r *http.Request, sess *Session) {
	files, err := sess.ReloadContextFiles()
	switch {
	case errors.Is(err, errRunning):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errNotSupported):
		writeError(w, http.StatusNotImplemented, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string][]string{"contextFiles": files})
	}
}

// handleBranch：{"timestamp": 用户消息的 timestamp} → {"text": 那条消息的文字}。
func (s *Server) handleBranch(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Timestamp int64 `json:"timestamp"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	text, err := sess.Branch(body.Timestamp)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, protocol.ErrBranchMessageNotFound):
			status = http.StatusNotFound
		case errors.Is(err, errRunning):
			status = http.StatusConflict
		case errors.Is(err, errNotSupported):
			status = http.StatusNotImplemented
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// handleClearQueue → {"steering": [...], "followUp": [...]}：清掉的文字，前端放回输入框。
func (s *Server) handleClearQueue(w http.ResponseWriter, r *http.Request, sess *Session) {
	steering, followUp, err := sess.ClearQueue()
	if err != nil {
		writeError(w, http.StatusNotImplemented, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"steering": steering, "followUp": followUp})
}

// handleAbortRetry → {"cancelled": 有没有正在等待的重试}。
func (s *Server) handleAbortRetry(w http.ResponseWriter, r *http.Request, sess *Session) {
	cancelled, err := sess.AbortRetry()
	if err != nil {
		writeError(w, http.StatusNotImplemented, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelled})
}

// handleName：{"name": …} → 会话摘要（title 已经换成新名字）。空名字清除名字。
func (s *Server) handleName(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := sess.SetName(body.Name); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNotSupported) {
			status = http.StatusNotImplemented
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess.Info())
}

// handleFork：{"timestamp": 用户消息的 timestamp} 或 {"clone": true} → {"session": 新会话的摘要, "text": 那条消息的文字}。
// 新会话的事件日志从 session_loaded 开始（和打开保存过的会话一样），前端切过去就能看到内容。
func (s *Server) handleFork(w http.ResponseWriter, r *http.Request, sess *Session) {
	var body struct {
		Timestamp int64 `json:"timestamp"`
		Clone     bool  `json:"clone"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	res, err := sess.Fork(body.Timestamp, body.Clone)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, protocol.ErrBranchMessageNotFound):
			status = http.StatusNotFound
		case errors.Is(err, errRunning):
			status = http.StatusConflict
		case errors.Is(err, errNotSupported):
			status = http.StatusNotImplemented
		}
		writeError(w, status, err.Error())
		return
	}
	now := time.Now()
	forked := newSession(StoredSession{ID: res.SessionID, Runner: res.Runner, Title: clipTitle(res.Title), CreatedAt: now, UpdatedAt: now, History: res.History}, s.opts.NeedsApproval, true)
	s.mu.Lock()
	s.putSessionLocked(forked)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"session": forked.Info(), "text": res.Text})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request, sess *Session) {
	st, err := sess.Stats()
	if err != nil {
		writeError(w, http.StatusNotImplemented, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request, sess *Session) {
	writeJSON(w, http.StatusOK, sess.Commands())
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
