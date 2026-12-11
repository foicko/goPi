package server

// SSE（Server-Sent Events）事件流：一个一直不结束的 HTTP 响应，服务器往里写一条条事件：
//
//	id: 12
//	data: {"id":12,"at":1763000000084,"event":{"type":"message_update",...}}
//	（空行表示一条事件结束）
//
// 浏览器的 EventSource 断线后会自动重连，并在请求头 Last-Event-ID 里带上最后收到的 id，
// 服务器从日志里把之后的事件补发给它，所以刷新页面、网络抖动都不会丢事件。
//
// SSE 的 id 写成 "epoch-编号"（例如 3f9a01c2-12），不是只写编号：服务重启后事件日志从 1 重新编号，
// 如果 id 只是编号，浏览器带着旧的 Last-Event-ID: 500 重连，服务器会以为它什么都不缺。
// 带上 epoch，对不上就说明是上一次启动的编号，从头补发（第一个事件是 session_loaded，前端据此重建界面）。

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gopi/protocol"
)

// mustMarshal 序列化一个 Envelope。它的字段都是已经序列化好的 JSON 或数字，不会失败。
func mustMarshal(env protocol.Envelope) []byte {
	b, err := json.Marshal(env)
	if err != nil {
		panic(err)
	}
	return b
}

// parseEventID 解析 Last-Event-ID："epoch-编号"。epoch 不是这次启动的，返回 0（从头补发）。
// 只有编号、没有 epoch 的（例如测试、curl 手写的）按这次启动的编号处理。
func (s *Server) parseEventID(v string) int64 {
	epoch, num, found := strings.Cut(v, "-")
	if !found {
		num = epoch
	} else if epoch != s.epoch {
		return 0
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// heartbeatInterval：没有事件时也定期写一行注释，防止代理或浏览器把空闲连接断掉，
// 也让服务器能及时发现客户端已经走了（写失败）。
const heartbeatInterval = 15 * time.Second

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	// http.ResponseWriter 默认会缓冲输出；SSE 需要每条事件立刻发出去，所以要能 Flush。
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming not supported")
		return
	}

	// 从哪里开始：重连时浏览器带 Last-Event-ID；第一次连接时前端也可以用 ?after= 指定。
	after := int64(0)
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		after = s.parseEventID(v)
	} else if v := r.URL.Query().Get("after"); v != "" {
		after, _ = strconv.ParseInt(v, 10, 64)
	}

	lease := s.acquireSession(r.PathValue("id"))
	defer lease.release()
	sess := s.requestSession(w, lease.id)
	if sess == nil {
		return
	}
	window := r.URL.Query().Get("view") == "window"
	backlog, events, unsubscribe := sess.subscribe(after, window)
	defer unsubscribe()
	lease.release()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // 告诉 nginx 之类的反向代理不要缓冲
	w.WriteHeader(http.StatusOK)

	write := func(id int64, data []byte) error {
		_, err := fmt.Fprintf(w, "id: %s-%d\ndata: %s\n\n", s.epoch, id, data)
		return err
	}
	writeEvent := func(env sessionEnvelope) error {
		wire := env.Envelope
		if !window && env.legacySnapshot != nil {
			data, err := json.Marshal(env.legacySnapshot)
			if err != nil {
				return err
			}
			wire.Event = data
		}
		data := mustMarshal(wire)
		if env.isSnapshot {
			slog.Info("session history snapshot", "session_id", sess.ID, "bytes", len(data), "window", window)
		}
		return write(wire.ID, data)
	}
	// 让浏览器断线后 1 秒重连（默认大约 3 秒）。
	fmt.Fprint(w, "retry: 1000\n\n")
	for _, env := range backlog {
		if writeEvent(env) != nil {
			return
		}
	}
	flusher.Flush()

	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done(): // 客户端断开
			return
		case env, ok := <-events:
			if !ok {
				return // 订阅者太慢被断开了；浏览器会带着 Last-Event-ID 重连
			}
			if writeEvent(env) != nil {
				return
			}
			// 一次把 channel 里已经排着的事件都写掉再 Flush，减少系统调用。
			for drained := false; !drained; {
				select {
				case env, ok := <-events:
					if !ok {
						flusher.Flush()
						return
					}
					if writeEvent(env) != nil {
						return
					}
				default:
					drained = true
				}
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
