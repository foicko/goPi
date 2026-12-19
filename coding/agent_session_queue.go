package coding

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gopi/agent"
	"gopi/ai"
	"gopi/protocol"
)

func (s *AgentSession) Steer(text string, images []ai.ImageContent) error {
	return s.enqueue(false, text, images)
}

func (s *AgentSession) FollowUp(text string, images []ai.ImageContent) error {
	return s.enqueue(true, text, images)
}

func (s *AgentSession) enqueue(followUp bool, text string, images []ai.ImageContent) error {
	msg := s.prepareUserMessage(userMessage(text, images, time.Now().UnixMilli()))
	s.queueMu.Lock()
	if s.runIO == nil {
		s.queueMu.Unlock()
		return protocol.ErrNotRunning
	}
	shown := text
	if len(images) > 0 {
		shown = strings.TrimSpace(text + " [图片 ×" + strconv.Itoa(len(images)) + "]")
	}
	s.queueLabels[msg] = shown
	s.queueOriginal[msg] = protocol.ReturnedPrompt{Text: text, Images: images}
	if followUp {
		s.agent.FollowUp(msg)
	} else {
		s.agent.Steer(msg)
	}
	io := *s.runIO
	ev := s.queueEvent(s.agent.QueuedMessages())
	s.queueMu.Unlock()
	emit(io, ev)
	return nil
}

func (s *AgentSession) dequeue(m ai.Message, io protocol.RunIO) {
	u, ok := m.(*ai.UserMessage)
	if !ok {
		return
	}
	s.queueMu.Lock()
	if _, ok := s.queueLabels[u]; !ok {
		s.queueMu.Unlock()
		return
	}
	delete(s.queueLabels, u)
	delete(s.queueOriginal, u)
	ev := s.queueEvent(s.agent.QueuedMessages())
	s.queueMu.Unlock()
	emit(io, ev)
}

// Labels preserve the original input before prompt expansion. The agent owns delivery.
func (s *AgentSession) queueEvent(messages []agent.QueuedMessage) protocol.QueueUpdateEvent {
	ev := protocol.QueueUpdateEvent{Steering: []string{}, FollowUp: []string{}}
	for _, q := range messages {
		u, _ := q.Message.(*ai.UserMessage)
		label, ok := s.queueLabels[u]
		if !ok {
			continue
		}
		if q.FollowUp {
			ev.FollowUp = append(ev.FollowUp, label)
		} else {
			ev.Steering = append(ev.Steering, label)
		}
	}
	return ev
}

func (s *AgentSession) openQueue(io protocol.RunIO) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	s.runIO = &io
	s.queueLabels = make(map[*ai.UserMessage]string)
	s.queueOriginal = make(map[*ai.UserMessage]protocol.ReturnedPrompt)
}

func (s *AgentSession) closeQueue(ctx context.Context, force bool) bool {
	s.queueMu.Lock()
	if s.runIO == nil {
		s.queueMu.Unlock()
		return true
	}
	if !force && ctx.Err() == nil && s.agent.HasQueuedMessages() && s.lastRunEndedNormally() {
		s.queueMu.Unlock()
		return false
	}
	io := *s.runIO
	s.runIO = nil
	ev := s.queueEvent(nil)
	for _, q := range s.agent.ClearAllQueues() {
		u, _ := q.Message.(*ai.UserMessage)
		if text, ok := s.queueLabels[u]; ok {
			ev.Discarded = append(ev.Discarded, text)
			ev.Returned = append(ev.Returned, s.queueOriginal[u])
		}
	}
	s.queueLabels = nil
	s.queueOriginal = nil
	s.queueMu.Unlock()
	if len(ev.Discarded) > 0 {
		emit(io, ev)
	}
	return true
}

func (s *AgentSession) ClearQueue() (steering, followUp []string) {
	s.queueMu.Lock()
	if s.runIO == nil {
		s.queueMu.Unlock()
		return []string{}, []string{}
	}
	io := *s.runIO
	removed := s.queueEvent(s.agent.ClearAllQueues())
	clear(s.queueLabels)
	clear(s.queueOriginal)
	empty := s.queueEvent(nil)
	s.queueMu.Unlock()
	emit(io, empty)
	return removed.Steering, removed.FollowUp
}

func (s *AgentSession) lastRunEndedNormally() bool {
	msgs := s.agent.State().Messages
	if len(msgs) == 0 {
		return false
	}
	a, ok := msgs[len(msgs)-1].(*ai.AssistantMessage)
	return ok && a.StopReason != ai.StopReasonError && a.StopReason != ai.StopReasonAborted
}
