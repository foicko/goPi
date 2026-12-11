// 线上事件的类型，和 docs/event-contract.md 一一对应。前端只认这些 JSON，不认识 Go 的任何类型。

export type StopReason = "stop" | "length" | "toolUse" | "error" | "aborted" | "";

export type TextContent = { type: "text"; text: string };
export type ThinkingContent = { type: "thinking"; thinking: string; redacted?: boolean };
export type ImageContent = { type: "image"; mimeType: string } & ({ data: string } | { url: string });
export type ToolCall = { type: "toolCall"; id: string; name: string; arguments: unknown; argumentsError?: string };
export type Content = TextContent | ThinkingContent | ImageContent | ToolCall;

export type HistoryPage = {
  messages: Message[];
  messageIds?: string[];
  before?: string;
  durationAfter?: Record<string, number>;
};

export type Usage = { input: number; output: number; cacheRead: number; cacheWrite: number; totalTokens: number };

export type UserMessage = { role: "user"; content: Content[]; timestamp: number };
export type AssistantMessage = {
  role: "assistant";
  content: Content[];
  model: string;
  provider: string;
  usage: Usage;
  stopReason: StopReason;
  errorMessage?: string;
  timestamp: number;
};
export type ToolResultMessage = {
  role: "toolResult";
  toolCallId: string;
  toolName: string;
  content: Content[];
  details?: unknown;
  isError: boolean;
  timestamp: number;
};
export type Message = UserMessage | AssistantMessage | ToolResultMessage;

/** assistantMessageEvent：ai.Event，只会是块事件。 */
export type BlockEvent = {
  type:
    | "text_start" | "text_delta" | "text_end"
    | "thinking_start" | "thinking_delta" | "thinking_end"
    | "toolcall_start" | "toolcall_delta" | "toolcall_end";
  contentIndex: number;
  delta?: string;
  content?: string;
  toolCall?: { id: string; name: string; arguments?: unknown };
};

export type ToolResult = { content: Content[]; details?: unknown };

export type AgentEvent =
  | { type: "agent_start" }
  | { type: "agent_end"; messages: Message[] }
  | { type: "turn_start" }
  | { type: "turn_end"; message: AssistantMessage; toolResults: ToolResultMessage[] }
  | { type: "message_start"; message: Message }
  | { type: "message_update"; assistantMessageEvent: BlockEvent }
  | { type: "message_end"; message: Message }
  | { type: "tool_execution_start"; toolCallId: string; toolName: string; args: unknown }
  | { type: "tool_execution_update"; toolCallId: string; toolName: string; args: unknown; partialResult: ToolResult }
  | { type: "tool_execution_end"; toolCallId: string; toolName: string; result: ToolResult; isError: boolean; durationMs?: number }
  | { type: "request_sent"; turn: number; provider: string; body: unknown; omitted?: boolean }
  | { type: "response_raw"; turn: number; provider: string; events: { event: string; data: string }[]; truncated?: boolean; omitted?: boolean }
  | { type: "tool_approval_request"; toolCallId: string; toolName: string; args: unknown }
  | { type: "tool_approval_resolved"; toolCallId: string; toolName: string; decision: Decision | "aborted" }
  | { type: "agent_settled"; aborted: boolean; errorMessage?: string }
  | { type: "auto_retry_start"; attempt: number; maxAttempts: number; delayMs: number; errorMessage: string }
  | { type: "auto_retry_end"; success: boolean; attempt: number; finalError?: string }
  // taskDurations：每个任务的用时（毫秒），键是开始这个任务的用户消息的 timestamp。
  | ({ type: "session_loaded"; sessionId: string; usage?: Usage; compactionUsage?: Usage[]; taskDurations?: Record<string, number> } & HistoryPage)
  | { type: "compaction_start"; reason: CompactionReason }
  // 插话 / 追加队列的当前内容。discarded：这次从队列里去掉、没有送进对话的消息（中断或出错时）。
  | { type: "queue_update"; steering: string[]; followUp: string[]; discarded?: string[] }
  | {
      type: "compaction_end";
      reason: CompactionReason;
      result: CompactionResult | null;
      aborted: boolean;
      willRetry: boolean;
      errorMessage?: string;
    };

export type CompactionReason = "manual" | "threshold" | "overflow";
export type CompactionResult = { summary: string; firstKeptEntryId: string; tokensBefore: number; usage?: Usage };

/** 压缩摘要在上下文里是一条带固定前缀的用户消息（session/messages.go，pi 的 COMPACTION_SUMMARY_PREFIX）。 */
export const COMPACTION_SUMMARY_PREFIX = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n";
export const COMPACTION_SUMMARY_SUFFIX = "\n</summary>";

export type Decision = "once" | "always" | "deny";

/** SSE 上传的外层：运行时给每个事件编号（从 1 开始）、打时间戳（Unix 毫秒）。 */
export type Envelope = { id: number; at: number; event: AgentEvent };
