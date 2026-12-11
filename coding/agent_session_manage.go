package coding

// AgentSession 管理会话的部分。对应 pi 的 agent-session.ts 和 agent-session-runtime.ts：
//
//	SetAutoCompactionEnabled ← setAutoCompactionEnabled（RPC 的 set_auto_compaction）
//	SetAutoRetryEnabled      ← setAutoRetryEnabled（RPC 的 set_auto_retry）
//	AbortRetry               ← abortRetry（RPC 的 abort_retry）
//	SessionName / SetSessionName ← sessionManager.getSessionName / setSessionName（RPC 的 set_session_name）
//	SessionStats             ← getSessionStats（RPC 的 get_session_stats）
//	Fork                     ← AgentSessionRuntime.fork（RPC 的 fork 和 clone）
//
// pi 的开关同时写进 settings.json；goPi 的开关只管这个会话，写设置是 cmd/gopi 的事（它在每次运行前按设置调用这两个方法）。

import (
	"errors"
	"strings"

	"gopi/agent"
	"gopi/ai"
	"gopi/coding/compaction"
	"gopi/protocol"
	"gopi/session"
)

var (
	_ protocol.RetryAborter    = (*AgentSession)(nil)
	_ protocol.SessionNamer    = (*AgentSession)(nil)
	_ protocol.SessionArchiver = (*AgentSession)(nil)
	_ protocol.StatsReporter   = (*AgentSession)(nil)
	_ protocol.Forker          = (*AgentSession)(nil)
)

// SetAutoCompactionEnabled 打开或关闭自动压缩（pi 的 setAutoCompactionEnabled）。手动压缩不受影响。
func (s *AgentSession) SetAutoCompactionEnabled(on bool) {
	s.mu.Lock()
	s.compaction.Enabled = on
	s.mu.Unlock()
}

// SetAutoRetryEnabled 打开或关闭临时性错误的自动重试（pi 的 setAutoRetryEnabled）。
func (s *AgentSession) SetAutoRetryEnabled(on bool) {
	s.mu.Lock()
	s.retry.Enabled = on
	s.mu.Unlock()
}

// AbortRetry 取消正在等待的重试（pi 的 abortRetry）：发 auto_retry_end（Retry cancelled），这次运行到此结束，
// 留在界面上的是那条错误。和中断（Abort）的区别：中断会取消整个运行，这里只是不再重试。没有在等重试时返回 false。
func (s *AgentSession) AbortRetry() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retryCancel == nil {
		return false
	}
	close(s.retryCancel)
	s.retryCancel = nil
	return true
}

// SessionName 是会话的名字（最后一个 session_info 条目）；没起名字时为空。
func (s *AgentSession) SessionName() string { return s.session.SessionName() }

// SetSessionName 给会话起名字（pi 的 setSessionName），空字符串清除名字。会话文件还没建（一条消息都没发）时，
// 名字先留在内存里，和第一条消息一起写进文件。
func (s *AgentSession) SetSessionName(name string) error {
	_, err := s.session.AppendSessionInfo(name)
	return err
}

// Archived 返回会话是否已归档。
func (s *AgentSession) Archived() bool { return s.session.Archived() }

// SetArchived 更新会话的归档状态。
func (s *AgentSession) SetArchived(archived bool) error {
	_, err := s.session.AppendArchived(archived)
	return err
}

// SessionStats 实现 protocol.StatsReporter（pi 的 getSessionStats）：整个会话文件的计数和用量，
// 加上当前上下文的估计大小（和自动压缩判断阈值用的是同一个估计）。
func (s *AgentSession) SessionStats() protocol.SessionStats {
	st := s.session.Stats()
	est := compaction.EstimateSessionContextTokens(s.session.GetBranch(""))
	s.mu.Lock()
	autoCompaction, autoRetry, reserve := s.compaction.Enabled, s.retry.Enabled, s.compaction.ReserveTokens
	s.mu.Unlock()
	return protocol.SessionStats{
		SessionFile: st.SessionFile, SessionID: st.SessionID,
		UserMessages: st.UserMessages, AssistantMessages: st.AssistantMessages,
		ToolCalls: st.ToolCalls, ToolResults: st.ToolResults, TotalMessages: st.TotalMessages,
		Tokens: st.Tokens, ContextTokens: est.Tokens, ContextWindow: s.agent.State().Model.ContextWindow,
		ReserveTokens: reserve, AutoCompaction: autoCompaction, AutoRetry: autoRetry,
	}
}

// Fork 实现 protocol.Forker（pi 的 AgentSessionRuntime.fork）：
//   - clone 为 false：从当前路径上 timestamp 为 userMessageTimestamp 的用户消息分叉，新会话到它的父条目为止
//     （pi 的 position "before"），那条消息的文字交回前端；
//   - clone 为 true：复制当前的整条路径（pi 的 clone，即 fork(leafId, {position: "at"})）。
//
// 新会话用和这个会话相同的参数（模型、工具、技能……）创建，原会话不变。pi 是把当前会话换成新会话，
// 原来的那个就关掉了；Web 界面可以同时开着多个会话，所以 goPi 让两个都留着。
func (s *AgentSession) Fork(userMessageTimestamp int64, clone bool) (protocol.ForkResult, error) {
	if !s.begin() {
		return protocol.ForkResult{}, agent.ErrAlreadyRunning
	}
	defer s.end()
	if len(s.unsaved) > 0 {
		return protocol.ForkResult{}, errors.New("请先继续会话以补写上次未保存的记录")
	}
	leaf, text := s.session.LeafID(), ""
	if clone {
		if leaf == "" {
			return protocol.ForkResult{}, errors.New("Cannot clone session: no current entry selected")
		}
	} else {
		target := findUserEntry(s.session.GetBranch(""), userMessageTimestamp)
		if target == nil {
			return protocol.ForkResult{}, ErrMessageNotFound
		}
		leaf, text = target.ParentID, userText(target.Message.(*ai.UserMessage))
	}
	sm, err := s.session.CreateBranchedSession(leaf)
	if err != nil {
		return protocol.ForkResult{}, err
	}
	opts := s.opts
	s.mu.Lock()
	opts.ContextFiles, opts.Skills, opts.PromptTemplates = s.prompt.ContextFiles, s.skills, s.templates
	opts.Preamble, opts.SystemPrompt, opts.AppendSystemPrompt = s.prompt.Preamble, s.prompt.CustomPrompt, s.prompt.AppendSystemPrompt
	retry, comp := s.retry, s.compaction
	s.mu.Unlock()
	// 新会话从这个会话现在的模型开始（运行前 settingsRunner 还会按设置再设一次）。
	st := s.agent.State()
	opts.Model, opts.ThinkingLevel = st.Model, st.ThinkingLevel
	ns, err := NewSession(opts, sm, retry)
	if err != nil {
		return protocol.ForkResult{}, err
	}
	ns.SetCompactionSettings(comp)
	return protocol.ForkResult{Runner: ns, SessionID: sm.ID(), Title: forkTitle(sm), History: sm.Transcript(), Text: text}, nil
}

// findUserEntry 在路径上从后往前找 timestamp 对应的用户消息条目。
func findUserEntry(path []*session.Entry, ts int64) *session.Entry {
	for i := len(path) - 1; i >= 0; i-- {
		if u, ok := path[i].Message.(*ai.UserMessage); ok && path[i].Type == session.TypeMessage && u.Timestamp == ts {
			return path[i]
		}
	}
	return nil
}

// forkTitle 是新会话在列表里的标题：有名字用名字，否则用第一条用户消息的第一行（和会话列表的规则一样）。
func forkTitle(sm *session.Manager) string {
	if name := sm.SessionName(); name != "" {
		return name
	}
	for _, m := range sm.Transcript() {
		if u, ok := m.(*ai.UserMessage); ok {
			line, _, _ := strings.Cut(strings.TrimSpace(userText(u)), "\n")
			return line
		}
	}
	return ""
}
