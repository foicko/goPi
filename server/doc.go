// Package server 是 agent 的 HTTP 适配器：命令走 POST，事件通过 SSE 推送。
//
//	POST /api/sessions                新建会话
//	GET  /api/sessions/{id}           获取会话
//	POST /api/sessions/{id}/prompt    发送用户消息
//	POST /api/sessions/{id}/steer     运行中插话（阶段 6）
//	POST /api/sessions/{id}/abort     中断
//	POST /api/sessions/{id}/approve   工具审批（once / always / deny）
//	GET  /api/sessions/{id}/events    SSE 事件流（阶段 4 起支持 Last-Event-ID 重放）
//
// 安全：只监听 127.0.0.1，启动时生成随机 token，校验 Origin/Host。
//
// 实现阶段：3。参考：study/05-event-protocol。
package server
