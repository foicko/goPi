package coding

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

type queuedMessage struct {
	followUp bool
	text     string
	msg      *ai.UserMessage
}

func (s *AgentSession) Steer(text string, images []ai.ImageContent) error {
	return s.enqueue(false, text, images)
}

func (s *AgentSession) FollowUp(text string, images []ai.ImageContent) error {
	return s.enqueue(true, text, images)
}

func (s *AgentSession) enqueue(followUp bool, text string, images []ai.ImageContent) error {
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

func (s *AgentSession) openQueue(io protocol.RunIO) {
	s.mu.Lock()
	s.runIO = &io
	s.mu.Unlock()
}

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

func (s *AgentSession) lastRunEndedNormally() bool {
	msgs := s.agent.State().Messages
	if len(msgs) == 0 {
		return false
	}
	a, ok := msgs[len(msgs)-1].(*ai.AssistantMessage)
	return ok && a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonAborted
}
