package coding

// AgentSession 的插话 / 追加队列。对应 pi 的 agent-session.ts：
//
//	Steer / FollowUp ← steer() / followUp()（经过 _queueSteer / _queueFollowUp）
//	enqueue          ← _queueSteer / _queueFollowUp：记下文字、发 queue_update、交给 agent 的队列
//	dequeue          ← _handleAgentEvent 里"用户消息开始时，把它从显示的队列里去掉"的那段
//	queueEventLocked ← _emitQueueUpdate
//	closeQueue       ← goPi 自己的：运行结束时决定"接着送"还是"丢掉"（见下）
//	ClearQueue       ← clearQueue
//
// 两层队列：agent.Agent 里的是真正会被送进对话的消息（循环在检查点取出）；这里的 queued 只是给界面看的
// "还在排队的文字"（pi 的 _steeringMessages / _followUpMessages）。消息被循环送进对话时，agent 会发它的
// message_start，dequeue 就把它从显示的队列里去掉。pi 按文字匹配（indexOf），goPi 按消息指针匹配，
// 两条一样的文字也不会认错。
//
// goPi 比 pi 多处理的两件事：
//  1. 插话在一次运行"快结束"时才到：循环已经过了最后一个检查点，消息留在 agent 的队列里。pi 留到下一次
//     prompt；goPi 在 Run 返回之前再看一次（closeQueue），还有就用 Continue 接着跑一次，把它送进去。
//  2. 运行被中断或出错结束时，还没送出去的消息从两个队列里清掉，queue_update 的 discarded 带着它们的文字，
//     前端放回输入框（pi 的 TUI 在中断时也是这样做的：restoreQueuedMessagesToEditor）。

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopi/ai"
	"gopi/protocol"
)

var (
	_ protocol.Queuer       = (*AgentSession)(nil)
	_ protocol.QueueClearer = (*AgentSession)(nil)
)

// queuedMessage 是一条排队中的消息。
type queuedMessage struct {
	followUp bool
	text     string
	msg      *ai.UserMessage // 交给 agent 队列的那条消息，dequeue 按它匹配
}

// Steer 在运行中插一句话（pi 的 steer）：当前回合的工具执行完之后、下一次请求模型之前送进对话。
// 没有在运行时返回 protocol.ErrNotRunning。
// images 是一起发的图片。文字和 prompt 一样会展开 /skill:名字 和 /模板名。
func (s *AgentSession) Steer(text string, images []ai.ImageContent) error {
	return s.enqueue(false, text, images)
}

// FollowUp 在运行中追加一条消息（pi 的 followUp）：agent 本来要停下时送进对话。
// 没有在运行时返回 protocol.ErrNotRunning。
func (s *AgentSession) FollowUp(text string, images []ai.ImageContent) error {
	return s.enqueue(true, text, images)
}

// enqueue 把消息放进 agent 的队列，并发出 queue_update（pi 的 _queueSteer / _queueFollowUp）。
//
// queueMu 保证 queue_update 按队列变化的顺序发出：enqueue 和 dequeue 可能在不同的 goroutine 里
// （HTTP 处理函数和 agent 的循环），如果只在 s.mu 里拍快照、在锁外发事件，后拍的快照可能先发出去，
// 界面就停在一个过时的队列上。发事件时不持有 s.mu：运行时的 Emit 有自己的锁，避免两把锁交叉。
func (s *AgentSession) enqueue(followUp bool, text string, images []ai.ImageContent) error {
	// 展开和缩放在拿锁之前做：缩放大图要一点时间，不该挡住循环。
	msg := s.prepareUserMessage(userMessage(text, images, time.Now().UnixMilli()))
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.mu.Lock()
	if s.runIO == nil {
		s.mu.Unlock()
		return protocol.ErrNotRunning
	}
	shown := text
	if len(images) > 0 {
		shown = strings.TrimSpace(text + " [图片 ×" + strconv.Itoa(len(images)) + "]")
	}
	s.queued = append(s.queued, queuedMessage{followUp: followUp, text: shown, msg: msg})
	ev := s.queueEventLocked(nil)
	io := *s.runIO
	if followUp {
		s.agent.FollowUp(msg)
	} else {
		s.agent.Steer(msg)
	}
	s.mu.Unlock()
	emit(io, ev)
	return nil
}

// dequeue 在一条用户消息开始时调用：如果它是排队的消息，从显示的队列里去掉并发 queue_update。
func (s *AgentSession) dequeue(m ai.Message, io protocol.RunIO) {
	u, ok := m.(*ai.UserMessage)
	if !ok {
		return
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.mu.Lock()
	i := slices.IndexFunc(s.queued, func(q queuedMessage) bool { return q.msg == u })
	if i < 0 {
		s.mu.Unlock()
		return
	}
	s.queued = slices.Delete(s.queued, i, i+1)
	ev := s.queueEventLocked(nil)
	s.mu.Unlock()
	emit(io, ev)
}

// queueEventLocked 拍下两个队列现在的内容（pi 的 _emitQueueUpdate）。调用时持有 s.mu。
func (s *AgentSession) queueEventLocked(discarded []string) protocol.QueueUpdateEvent {
	ev := protocol.QueueUpdateEvent{Steering: []string{}, FollowUp: []string{}, Discarded: discarded}
	for _, q := range s.queued {
		if q.followUp {
			ev.FollowUp = append(ev.FollowUp, q.text)
		} else {
			ev.Steering = append(ev.Steering, q.text)
		}
	}
	return ev
}

// openQueue 在 Run 开始时调用：从现在起可以插话和追加。
func (s *AgentSession) openQueue(io protocol.RunIO) {
	s.mu.Lock()
	s.runIO = &io
	s.mu.Unlock()
}

// closeQueue 在一次运行（连同它的重试和压缩）结束后调用，决定 Run 能不能返回：
//
//   - 返回 false：agent 的队列里还有消息，而且上一次运行正常结束（没有被中断、没有出错），
//     调用方应该 Continue 一次把它们送进去，然后再来问；
//   - 返回 true：关上队列（之后的 Steer / FollowUp 返回 ErrNotRunning，运行时会把它当作新的 prompt），
//     剩下没送出去的消息清掉，用 queue_update 的 discarded 告诉前端。
//
// "检查还有没有"和"关上"在同一把锁里：不会有一条插话恰好在两者之间进来、又没人处理。
// force 为 true 时不管队列里有什么都关上（Run 因为错误提前返回）。
func (s *AgentSession) closeQueue(ctx context.Context, force bool) bool {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.mu.Lock()
	if s.runIO == nil {
		s.mu.Unlock()
		return true
	}
	if !force && ctx.Err() == nil && s.agent.HasQueuedMessages() && s.lastRunEndedNormally() {
		s.mu.Unlock()
		return false
	}
	io := *s.runIO
	s.runIO = nil
	s.agent.ClearAllQueues()
	var discarded []string
	for _, q := range s.queued {
		discarded = append(discarded, q.text)
	}
	s.queued = nil
	s.mu.Unlock()
	if len(discarded) > 0 {
		emit(io, protocol.QueueUpdateEvent{Steering: []string{}, FollowUp: []string{}, Discarded: discarded})
	}
	return true
}

// ClearQueue 清空两个队列（pi 的 clearQueue），返回清掉的文字，前端把它们放回输入框。
// 和中断时的丢弃不同，这里的 queue_update 不带 discarded：文字已经在返回值里交给调用方了。
func (s *AgentSession) ClearQueue() (steering, followUp []string) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.mu.Lock()
	steering, followUp = []string{}, []string{}
	if s.runIO == nil {
		s.mu.Unlock()
		return steering, followUp
	}
	s.agent.ClearAllQueues()
	for _, q := range s.queued {
		if q.followUp {
			followUp = append(followUp, q.text)
		} else {
			steering = append(steering, q.text)
		}
	}
	s.queued = nil
	io := *s.runIO
	ev := s.queueEventLocked(nil)
	s.mu.Unlock()
	emit(io, ev)
	return steering, followUp
}

// lastRunEndedNormally：agent 历史的最后一条是正常结束的 assistant 消息（Continue 只能从这里接着送队列）。
// 出错或被中断时不接着送：pi 的循环在这两种情况下也不看队列，直接停下。
func (s *AgentSession) lastRunEndedNormally() bool {
	msgs := s.agent.State().Messages
	if len(msgs) == 0 {
		return false
	}
	a, ok := msgs[len(msgs)-1].(*ai.AssistantMessage)
	return ok && a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonAborted
}
