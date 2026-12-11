package server

// 会话从哪里来：新建、按 id 打开保存过的、列出保存过的。
//
// server 不知道会话存在哪里、怎么存（那是 gopi/session 和 cmd/gopi 的事），只通过 SessionStore 要 Runner。
// 没给 SessionStore 时用 memoryStore：会话只在内存里，服务一停就没了（演示模式、测试）。
//
// pi 没有对应的东西：pi 一个进程只有一个会话，启动时用 --continue / --session 选好。
// Web 版要同时开多个会话、重启服务后还能回到原来的会话，所以需要一个"会话目录"。

import (
	"context"
	"errors"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

// ErrSessionNotFound：SessionStore.Open 找不到这个 id。
var ErrSessionNotFound = errors.New("no such session")

// SessionStore 是 server 对会话存储的全部要求。
type SessionStore interface {
	// Create 新建一个会话。
	Create() (StoredSession, error)
	// Open 打开一个保存过的会话，History 是恢复出来的消息。找不到时返回 ErrSessionNotFound。
	Open(id string) (StoredSession, error)
	// List 列出保存过的会话（不需要打开它们）。
	List() ([]StoredInfo, error)
}

// SessionDeleter 是 SessionStore 的可选接口：从持久化存储里删除一个会话文件。
type SessionDeleter interface {
	Delete(id string) error
}

// NonresidentSessionLister can skip files already summarized by the server.
type NonresidentSessionLister interface {
	ListNonresident(context.Context, map[string]struct{}) ([]StoredInfo, error)
}

// StoredSession 是 Create / Open 的结果：一个可以运行的 Runner，加上界面要显示的信息。
type StoredSession struct {
	ID        string
	Runner    protocol.Runner
	Title     string
	Archived  bool
	CreatedAt time.Time
	UpdatedAt time.Time
	// History 是从磁盘恢复出来的消息。Open 得到的会话，事件日志的第一个事件是带着它的 session_loaded。
	History []ai.Message
}

// StoredInfo 是会话列表里一个还没打开的会话。
type StoredInfo struct {
	ID        string
	Title     string
	Archived  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// memoryStore 是只在内存里的会话：用 Options.NewRunner 创建，打不开、列不出任何保存过的会话。
type memoryStore struct {
	newRunner func() (protocol.Runner, error)
}

func (m memoryStore) Create() (StoredSession, error) {
	r, err := m.newRunner()
	if err != nil {
		return StoredSession{}, err
	}
	now := time.Now()
	return StoredSession{ID: randomHex(8), Runner: r, CreatedAt: now, UpdatedAt: now}, nil
}

func (memoryStore) Open(string) (StoredSession, error) { return StoredSession{}, ErrSessionNotFound }
func (memoryStore) List() ([]StoredInfo, error)        { return nil, nil }
