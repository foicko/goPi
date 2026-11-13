# @earendil-works/pi-ai

> 【中文译本】这是 pi 的 `packages/ai/README.md` 的中文翻译。代码块里只翻译了注释，代码本身没有改动。英文原文见 `../../reference/pi-mono/packages/ai/README.md`。
> 术语对照：provider 不译（指 LLM 服务商在 pi 里的运行时单元），API implementation = API 实现（即线上协议），catalog = 模型目录，auth = 鉴权，handoff = 交接，stream = 流 / 流式输出。
> goPi 只需要关心：快速开始、工具、思考、停止原因、错误处理与中断、Faux Provider、跨 provider 交接、System 消息、上下文序列化。其余（图像、分类、OAuth、打包、各厂商细节）可以跳过。

统一的 LLM API：支持 provider 集合、自动解析鉴权、统计 token 和费用、简单的上下文持久化，并且能在会话中途把对话交接给其他模型。

**注意**：聊天模型目录只收录支持工具调用（function calling）的模型，因为这对 agent 式的工作流是必不可少的。图像和分类器目录则按各自操作所需的能力来收录。

## 目录

- [支持的 Provider](#支持的-provider)
- [安装](#安装)
- [快速开始](#快速开始)
- [Provider 与模型](#provider-与模型)
  - [Provider 工厂](#provider-工厂)
  - [全部内置 Provider](#全部内置-provider)
  - [查询模型](#查询模型)
  - [静态读取模型目录](#静态读取模型目录)
  - [动态 Provider](#动态-provider)
- [鉴权](#鉴权)
  - [鉴权的解析过程](#鉴权的解析过程)
  - [变换请求头](#变换请求头)
  - [客户端身份](#客户端身份)
  - [凭据存储](#凭据存储)
  - [环境变量](#环境变量)
- [工具](#工具)
  - [定义工具](#定义工具)
  - [处理工具调用](#处理工具调用)
  - [用残缺 JSON 流式处理工具调用](#用残缺-json-流式处理工具调用)
  - [校验工具参数](#校验工具参数)
  - [完整的事件参考](#完整的事件参考)
- [图像输入](#图像输入)
- [图像生成](#图像生成)
- [分类](#分类)
- [思考/推理](#思考推理)
  - [统一接口（streamSimple/completeSimple）](#统一接口streamsimplecompletesimple)
  - [Provider 专属选项（stream/complete）](#provider-专属选项streamcomplete)
  - [流式输出思考内容](#流式输出思考内容)
- [停止原因](#停止原因)
- [遥测](#遥测)
- [错误处理](#错误处理)
  - [中断请求](#中断请求)
  - [中断后继续](#中断后继续)
  - [调试发给 Provider 的请求体](#调试发给-provider-的请求体)
  - [观察 Provider 的原始流事件](#观察-provider-的原始流事件)
- [自定义 Provider](#自定义-provider)
  - [createProvider()](#createprovider)
  - [直接调用 API 实现](#直接调用-api-实现)
  - [OpenAI 兼容性设置](#openai-兼容性设置)
- [用于测试的 Faux Provider](#用于测试的-faux-provider)
- [跨 Provider 交接](#跨-provider-交接)
- [System 消息](#system-消息)
- [上下文序列化](#上下文序列化)
- [在浏览器中使用](#在浏览器中使用)
- [打包与 Tree Shaking](#打包与-tree-shaking)
- [OAuth Provider](#oauth-provider)
  - [Vertex AI](#vertex-ai)
  - [命令行登录](#命令行登录)
  - [以编程方式使用 OAuth](#以编程方式使用-oauth)
- [从旧的全局 API 迁移](#从旧的全局-api-迁移)
- [开发](#开发)
- [许可证](#许可证)

## 支持的 Provider

- **OpenAI**（包括 Decisions 分类器 API）
- **Ant Ling**
- **Azure OpenAI (Responses)**
- **OpenAI Codex**（ChatGPT Plus/Pro 订阅，需要 OAuth，见下文）
- **Radius**（API key 或 OAuth，网关模型目录会动态刷新）
- **TypeSafe**（System One 分类器 API）
- **DeepSeek**
- **NVIDIA NIM**
- **Anthropic**
- **Google**
- **Vertex AI**（通过 Vertex AI 使用 Gemini）
- **Mistral**
- **Groq**
- **Cerebras**
- **Cloudflare AI Gateway**
- **Cloudflare Workers AI**
- **xAI**
- **OpenRouter**
- **Vercel AI Gateway**
- **ZAI Coding Plan (Global)**（中国区是单独的 provider）
- **MiniMax**（中国区是单独的 provider）
- **Together AI**
- **Baseten**
- **Hugging Face**
- **Moonshot AI**（中国区是单独的 provider）
- **GitHub Copilot**（需要 OAuth，见下文）
- **Amazon Bedrock**
- **OpenCode Zen**
- **OpenCode Go**
- **Fireworks**（使用兼容 OpenAI 和 Anthropic 的 API）
- **Kimi For Coding**（Moonshot AI 的订阅端点，使用兼容 Anthropic 的 API）
- **Meta**（Model API，使用兼容 OpenAI Responses 的 API）
- **Qwen Token Plan**（团队版和个人版是两个 provider，各自还有中国区 provider）
- **Xiaomi MiMo**（默认使用按 API 计费的端点，`cn`/`ams`/`sgp` 区域的 Token Plan 是单独的 provider）
- **任何兼容 OpenAI 的 API**：Ollama、vLLM、LM Studio 等

## 安装

```bash
npm install @earendil-works/pi-ai
```

工具参数使用 JSON Schema。示例里用 `@earendil-works/pi-schema` 来构造它，这样还能为参数提供类型（`npm install @earendil-works/pi-schema`）；TypeBox schema 和普通的 JSON Schema 对象也都可以用。

## 快速开始

先构建一个由 provider 组成的 `Models` 集合，再通过它发起流式请求。最快的方式是注册所有内置 provider；在意打包体积的应用则只注册需要的 provider（见 [Provider Factories](#provider-工厂) 和 [Bundling and Tree Shaking](#打包与-tree-shaking)）。

```typescript
import { type Context, type Tool } from '@earendil-works/pi-ai';
import { builtinModels } from '@earendil-works/pi-ai/providers/all';
import { obj, opt, str } from '@earendil-works/pi-schema';

// 注册了所有内置 provider 的 Models 集合
const models = builtinModels();

// 在集合里同步查找模型
const model = models.getModel('openai', 'gpt-4o-mini')!;

// 用 JSON Schema 定义工具；pi-schema 的构造函数还能为参数提供类型
const tools: Tool[] = [{
  name: 'get_time',
  description: 'Get the current time',
  parameters: obj({
    timezone: opt(str({ description: 'Optional timezone (e.g., America/New_York)' }))
  })
}];

// 构建对话上下文（很容易序列化，也能在不同模型之间传递）
const context: Context = {
  systemPrompt: 'You are a helpful assistant.',
  messages: [{ role: 'user', content: 'What time is it?', timestamp: Date.now() }],
  tools
};

// 方式 1：流式输出，处理所有事件类型。
// 鉴权由 provider 解析（这里是从环境变量读取 OPENAI_API_KEY）。
const s = models.stream(model, context);

for await (const event of s) {
  switch (event.type) {
    case 'start':
      console.log(`Starting with ${event.partial.model}`);
      break;
    case 'text_start':
      console.log('\n[Text started]');
      break;
    case 'text_delta':
      process.stdout.write(event.delta);
      break;
    case 'text_end':
      console.log('\n[Text ended]');
      break;
    case 'thinking_start':
      console.log('[Model is thinking...]');
      break;
    case 'thinking_delta':
      process.stdout.write(event.delta);
      break;
    case 'thinking_end':
      console.log('[Thinking complete]');
      break;
    case 'toolcall_start':
      console.log(`\n[Tool call started: index ${event.contentIndex}]`);
      break;
    case 'toolcall_delta':
      // 工具参数正在流式到达，目前还不完整
      const partialCall = event.partial.content[event.contentIndex];
      if (partialCall.type === 'toolCall') {
        console.log(`[Streaming args for ${partialCall.name}]`);
      }
      break;
    case 'toolcall_end':
      console.log(`\nTool called: ${event.toolCall.name}`);
      console.log(`Arguments: ${JSON.stringify(event.toolCall.arguments)}`);
      break;
    case 'done':
      console.log(`\nFinished: ${event.reason}`);
      break;
    case 'error':
      console.error(`Error: ${event.error.errorMessage}`);
      break;
  }
}

// 流结束后取得最终消息，加入上下文
const finalMessage = await s.result();
context.messages.push(finalMessage);

// 如果有工具调用，就处理它们
const toolCalls = finalMessage.content.filter(b => b.type === 'toolCall');
for (const call of toolCalls) {
  const result = call.name === 'get_time'
    ? new Date().toLocaleString('en-US', {
        timeZone: call.arguments.timezone || 'UTC',
        dateStyle: 'full',
        timeStyle: 'long'
      })
    : 'Unknown tool';

  // 把工具结果加入上下文（支持文本和图片）
  context.messages.push({
    role: 'toolResult',
    toolCallId: call.id,
    toolName: call.name,
    content: [{ type: 'text', text: result }],
    isError: false,
    timestamp: Date.now()
  });
}

// 如果有工具调用，就继续请求
if (toolCalls.length > 0) {
  const continuation = await models.complete(model, context);
  context.messages.push(continuation);
  console.log('After tool execution:', continuation.content);
}

console.log(`Total tokens: ${finalMessage.usage.input} in, ${finalMessage.usage.output} out`);
console.log(`Cost: $${finalMessage.usage.cost.total.toFixed(4)}`);

// 方式 2：不用流式，直接拿到完整回复
const response = await models.complete(model, context);

for (const block of response.content) {
  if (block.type === 'text') {
    console.log(block.text);
  } else if (block.type === 'toolCall') {
    console.log(`Tool: ${block.name}(${JSON.stringify(block.arguments)})`);
  }
}
```

当 `usage.cost.total` 是 provider 报告的实际计费金额时，`usage.cost.totalFromProvider` 为 `true`；如果是按模型目录里的单价估算的，则为 `false`。没有这个值（例如在这个字段出现之前录制的会话）也表示 `false`。

本 README 后面的代码片段都假定已经像这样建好了一个 `models` 集合（并注册了相关的 provider）。

`usage.cost.total` 是能拿到的最准确的总费用。对于 OpenRouter 的聊天回复，它使用 OpenRouter 报告的费用；对于 BYOK（自带 key）请求，其中既包括 OpenRouter 的收费，也包括上游推理的费用。如果拿不到 provider 的计费数据，或者数据无效，就退回按模型目录的单价估算。`input`、`output`、`cacheRead`、`cacheWrite` 这几项费用始终是按目录估算的，加起来不一定等于 provider 报告的总额。

## Provider 与模型

**provider** 是运行时的单元：它拥有自己的模型目录、自己的鉴权（解析 API key、OAuth 流程）和自己的流式行为。`Models` 集合持有多个 provider，并把每个请求路由给拥有对应模型的那个 provider。

provider 内部共享 **API 实现**（即线上协议）：Anthropic 的模型用 `anthropic-messages`，OpenAI 用 `openai-responses`，而 xAI、Groq、Cerebras、OpenRouter 和大多数其他 provider 共用 `openai-completions`。混用多种 API 的 provider（GitHub Copilot、OpenCode Zen）按模型分别分发。

### Provider 工厂

只需要特定 provider 的应用，可以使用每个内置 provider 对应的工厂函数。每个工厂都是一个子路径导入，只会引入该 provider 的模型目录：

```typescript
import { anthropicProvider } from '@earendil-works/pi-ai/providers/anthropic';
import { openaiProvider } from '@earendil-works/pi-ai/providers/openai';
import { openrouterProvider } from '@earendil-works/pi-ai/providers/openrouter';
import { amazonBedrockProvider } from '@earendil-works/pi-ai/providers/amazon-bedrock';
// ……"支持的 Provider"列表里的每个 provider 各有一个模块

const models = createModels();
models.setProvider(anthropicProvider());
models.setProvider(openrouterProvider());
```

provider 工厂只导入自己的模型目录和一个惰性加载的 API 包装层，不会导入其他 provider。配合打包工具的代码分割，SDK 实现（`@anthropic-ai/sdk`、`openai`、`@google/genai` 等）会留在惰性加载的代码块里，第一次请求该 API 的模型时才加载。

### 全部内置 Provider

想要全部 provider 的应用（就像"快速开始"里那样）：

```typescript
import { builtinModels } from '@earendil-works/pi-ai/providers/all';

const models = builtinModels(); // 注册了所有内置 provider 的 Models 集合
```

这会导入所有模型目录和每个内置 provider 工厂，是一个体积大、需要显式选择的入口。`builtinModels()` 接受和 `createModels()` 相同的选项（`credentials`、`authContext`）；如果你想把它们注册到自己的集合上，`builtinProviders()` 会返回 provider 数组。

### 查询模型

读取操作是同步的，返回最近一次已知的列表：

```typescript
const providers = models.getProviders();           // 已注册的 Provider 对象
const provider = models.getProvider('anthropic');  // 单个 provider

const all = models.getModels();                    // 所有 provider 的全部聊天模型
const anthropicModels = models.getModels('anthropic');
const model = models.getModel('anthropic', 'claude-sonnet-4-5');

for (const m of anthropicModels) {
  console.log(`${m.id}: ${m.name}`);
  console.log(`  API: ${m.api}`);
  console.log(`  Context: ${m.contextWindow} tokens`);
  console.log(`  Vision: ${m.input.includes('image')}`);
  console.log(`  Reasoning: ${m.reasoning}`);
}
```

不带限定的读取 `getModels()`/`getModel()`/`getAvailable()` 返回可以用于 `stream()` 的聊天模型（`Model<Api>`）。`*OfType` 系列返回某一种类型的模型，`getAllModels()`/`getAllAvailable()` 则以 `AnyModel` 的形式返回所有类型：

```typescript
const images = models.getModelsOfType('image', 'openrouter');           // ImageModel[]
const flux = models.getModelOfType('image', 'openrouter', 'black-forest-labs/flux.2-pro');
const jev = models.getModelOfType('classifier', 'typesafe', 'jev-latest');
const availableImages = await models.getAvailableOfType('image');
const everything = models.getAllModels();                               // AnyModel[]
```

模型的 `type` 决定了哪种操作接受它：聊天模型用于流式对话，`type: "image"` 的模型用于生成图像，`type: "classifier"` 的模型用于对结构化状态做分类。聊天模型的 `type` 是可选的，所以没有 `type` 的模型就是聊天模型。不要直接比较 `type`；对混合列表用 `isModelType()` 收窄类型，或者用 `getModelType()` 读取实际的类型：

```typescript
import { isModelType } from '@earendil-works/pi-ai';

for (const model of models.getAllModels()) {
  if (isModelType(model, 'image')) {
    // model: ImageModel<ImageApi>
  }
}
```

ID 在同一个 provider 的同一种类型内唯一；同一个上游模型可能因为用于不同的操作而有多个条目。在 provider 上，`getModels()` 返回聊天模型，可选的 `getAllModels()` 返回所有类型；只有聊天模型的 provider 可以不实现它。

动态列出的聊天模型类型是 `Model<Api>`。需要针对特定 API 的选项类型时，用 `hasApi()` 守卫来收窄：

```typescript
import { hasApi } from '@earendil-works/pi-ai';

const m = models.getModel('anthropic', 'claude-sonnet-4-5');
if (m && hasApi(m, 'anthropic-messages')) {
  // m: Model<'anthropic-messages'> —— 流式选项有完整的类型
  models.stream(m, context, { thinkingEnabled: true, thinkingBudgetTokens: 2048 });
}
```

### 静态读取模型目录

给那些想要生成好的内置模型目录、并且需要完整字面量类型（provider 和模型 ID 能自动补全）的工具使用，不依赖任何集合：

```typescript
import {
  getAllBuiltinModels,
  getBuiltinClassifierModel,
  getBuiltinClassifierModels,
  getBuiltinImageModel,
  getBuiltinImageModels,
  getBuiltinModel,
  getBuiltinModels,
  getBuiltinProviders,
} from '@earendil-works/pi-ai/providers/all';

const model = getBuiltinModel('openai', 'gpt-4o-mini'); // 类型为 Model<'openai-responses'>
const radius = getBuiltinModel('radius', 'balanced');   // 类型为 Model<'pi-messages'>
const flux = getBuiltinImageModel('openrouter', 'black-forest-labs/flux.2-pro');
const jev = getBuiltinClassifierModel('typesafe', 'jev-latest');
const providers = getBuiltinProviders();
const openrouterChat = getBuiltinModels('openrouter');        // Model[]
const openrouterImages = getBuiltinImageModels('openrouter'); // ImageModel[]
const typesafeClassifiers = getBuiltinClassifierModels('typesafe'); // ClassifierModel[]
const openrouterAll = getAllBuiltinModels('openrouter');      // AnyModel[]
```

### 动态 Provider

provider 的模型列表可以是动态的（比如一个 llama.cpp 服务器，或者 OpenRouter 的实时列表）。读取仍然是同步的；拉取是一个显式的异步操作：

```typescript
// getModels() 返回最近一次已知的列表（第一次刷新之前为空）
await models.refresh({ providers: ['llamacpp'] }); // 刷新一个 provider
await models.refresh();                            // 并发刷新所有 provider，尽力而为
const fresh = models.getModel('llamacpp', 'qwen3-30b');
```

对静态的内置 provider 调用 `refresh()` 不会做任何事。Radius 既是静态的也是动态的：它自带公开的 `radius.pi.dev` 模型目录，供同步查找 API；在配置了鉴权的情况下刷新时，再把缓存的和新拉取的 `/v1/config` 模型叠加上去。构建动态 provider 的方法见 [createProvider()](#createprovider)。

## 鉴权

每个 provider 自己负责鉴权：API key 怎么解析（已存储的凭据、环境变量、AWS profile 或 gcloud ADC 之类的环境来源），以及在支持的情况下，OAuth 的登录和刷新流程。

### 鉴权的解析过程

调用 `models.stream()` 时，集合会通过拥有该模型的 provider 解析鉴权，并合并进请求里。每次请求显式传入的值总是优先：

```typescript
// 通过 provider 解析（环境变量、已存储的凭据、OAuth token）：
await models.complete(model, context);

// 显式传入的 key 优先于 provider 解析出的任何值：
await models.complete(model, context, { apiKey: 'sk-explicit' });
```

不发请求也可以查看解析结果。传入 provider ID 得到 provider 级别的鉴权，传入模型则会额外包含它的静态 `model.headers`：

```typescript
const providerAuth = await models.getAuth(model.provider);
const modelAuth = await models.getAuth(model);

if (modelAuth) {
  console.log(`configured via ${modelAuth.source}`); // 例如 "ANTHROPIC_API_KEY"、"OAuth"、"stored credential"
  console.log(modelAuth.auth.headers);              // provider 的鉴权头 + model.headers
} else {
  console.log('not configured');
}
```

两种重载都会解析凭据，必要时刷新过期的 OAuth，并可能返回由鉴权得出的 `apiKey`、`headers` 或 `baseUrl`。对于没有配置的 provider，`getAuth()` 返回 `undefined`；真正出了问题时则以 `ModelsError` 拒绝（`"oauth"`：token 刷新失败，凭据会保留以便重新登录；`"auth"`：key 解析失败或凭据存储出错）。发请求的路径会把同样的失败作为流错误报告出来。

`getAuth()`、`checkAuth()`、`getAvailable()`、登录和登出，都可以通过已有的选项或交互对象接受调用方的取消信号；不提供信号时没有时间限制。provider 的 `login`、`ApiKeyAuth.check`、`ApiKeyAuth.resolve` 和 `OAuthAuth.refresh` 实现总会收到一个具体的信号，并且在执行阻塞操作时必须响应它。

### 变换请求头

`Models.stream()`、`complete()`、`streamSimple()` 和 `completeSimple()` 接受一个只属于 Models 的 `transformHeaders` 选项。它在 provider 鉴权、`model.headers` 和显式的 `options.headers` 合并之后、分发给 provider 之前运行一次：

```typescript
const response = await models.completeSimple(model, context, {
  headers: { "X-Client": "my-app" },
  transformHeaders: async (headers) => ({
    ...headers,
    "X-Request-ID": crypto.randomUUID(),
  }),
});
```

顺序是：

```text
provider auth headers -> model.headers -> explicit options.headers -> transformHeaders -> Provider.stream*()
```

（即：provider 鉴权头 → model.headers → 显式的 options.headers → transformHeaders → Provider.stream*()。）

头的名字按不区分大小写的方式合并。显式的头会覆盖鉴权头和模型头，而变换函数拥有最终的控制权；对某个头返回 `null`，可以去掉那些支持删除的底层默认值。

`transformHeaders` 属于 `Models`，不属于 `Provider`。`Models` 的实现必须自己消费它，并在调用 `Provider.stream*()` 之前把它去掉。provider 的实现收到的仍然是普通的 `ApiStreamOptions` 或 `SimpleStreamOptions`，永远不需要自己处理这个变换。请用这个选项，而不要在 `stream*()` 之前调用 `getAuth(model)`，那样会把请求的鉴权解析两次。

### 客户端身份

`identity` 控制请求如何向 provider 表明调用方应用的身份。可以在 `createModels()` 上设置为默认值，也可以按请求设置；请求里的字段会逐个覆盖 `Models` 的默认字段：

```typescript
const models = createModels({
  identity: {
    userAgent: 'detailed',
    version: '2.1.0',
    attribution: { name: 'my-app', url: 'https://my-app.example', categories: ['cloud-agent'] },
  },
});

await models.completeSimple(model, context, { identity: { attribution: null } });
```

- `userAgent`：`"detailed"`（默认）发送 `pi/<version> (<platform>; <runtime>; <arch>)`，`"short"` 发送 `pi`，`{ custom: "..." }` 发送给定的值。在 Bedrock 上，这个值会追加到 AWS SDK 的 user agent 后面。
- `version`：详细 `User-Agent` 里的版本号。默认是 pi-ai 的版本。
- `attribution`：provider 的归属头。不设置（默认）或设为 `null` 时不发送；`null` 还会关掉从合并后的身份里继承的归属信息。`{ name, url, categories? }` 会映射到各 provider 的头：
  - OpenRouter：`HTTP-Referer: <url>`（应用在 OpenRouter 排行榜里的身份，按来源分组）、`X-OpenRouter-Title: <name>`，以及 `X-OpenRouter-Categories`（逗号分隔）。
  - NVIDIA NIM：`X-BILLING-INVOKE-ORIGIN: <name>`，首字母大写。
  - OpenCode：`x-opencode-client: <name>`。

  `PI_ATTRIBUTION` 是 pi 自己的归属信息：`{ name: "pi", url: "https://pi.dev", categories: ["cli-agent"] }`。

身份相关的头是默认值，优先级低于 provider、模型和请求的头，所以配置的头会胜出，而请求里设为 `null` 的头会把它去掉。发送固定客户端身份的 provider（比如 GitHub Copilot 和 Anthropic OAuth）会保留它们自己的身份。`withClientIdentity(models, identity)` 返回一个包装过的 `Models`（或 `MutableModels`），它的请求会用 `identity` 覆盖创建 `Models` 时的身份，适合那些从宿主那里拿到 `Models` 的库使用。`identity` 是普通的 JSON，可以和其他请求选项一起持久化。

### 凭据存储

已存储的凭据（交互式输入的 API key、OAuth token）放在 `CredentialStore` 里——每个 provider 一份带类型标签的凭据。pi-ai 自带一个内存中的默认实现；应用可以注入持久化的存储：

```typescript
import { createModels, type CredentialStore } from '@earendil-works/pi-ai';

const models = createModels({ credentials: myFileBackedStore });
// builtinModels() 接受相同的选项：
// const models = builtinModels({ credentials: myFileBackedStore });
```

接口约定很小：`read(providerId)`；`list()` 返回不含机密的 `{ providerId, type }` 元数据；`modify(providerId, fn)`（唯一的写入路径——串行化的读-改-写）；以及 `delete(providerId)`。每个操作都接受可选的取消选项。列举时不得解析出机密，也不得执行配置的取 key 命令。OAuth token 的刷新在 `modify` 里进行，所以并发的请求和进程不会对一个已轮换的 token 重复刷新。已存储的凭据*拥有*它的 provider：只有在什么都没存储时才会去查环境变量，刷新失败也绝不会悄悄退回使用环境变量里的 key。

API key 类型的凭据和 pi 的 `auth.json` 使用相同的类型区分字段，并且可以携带 provider 级别的环境变量和配置值：

```typescript
const credential = {
  type: 'api_key',
  key: '...',
  env: {
    CLOUDFLARE_ACCOUNT_ID: 'account-id',
    CLOUDFLARE_GATEWAY_ID: 'gateway-id'
  }
} as const;
```

### 环境变量

内置 provider 会解析下面这些环境变量（在 Node.js 中；在浏览器中请显式传入 `apiKey`）：

| Provider | 环境变量 |
|----------|------------------------|
| OpenAI | `OPENAI_API_KEY` |
| Ant Ling | `ANT_LING_API_KEY` |
| Azure OpenAI | `AZURE_OPENAI_API_KEY` + `AZURE_OPENAI_BASE_URL`（例如 `https://{resource}.ai.azure.com`）或 `AZURE_OPENAI_RESOURCE_NAME`。支持 `*.openai.azure.com`、`*.cognitiveservices.azure.com` 和 `*.ai.azure.com`；根端点会自动规范化为 `/openai/v1`。可选：`AZURE_OPENAI_API_VERSION`（默认 `v1`）、`AZURE_OPENAI_DEPLOYMENT_NAME_MAP`。 |
| Anthropic | `ANTHROPIC_API_KEY` 或 `ANTHROPIC_OAUTH_TOKEN` |
| Radius | `RADIUS_API_KEY` |
| TypeSafe | `TYPESAFE_API_KEY` |
| DeepSeek | `DEEPSEEK_API_KEY` |
| NVIDIA NIM | `NVIDIA_API_KEY` |
| Google | `GEMINI_API_KEY` |
| Vertex AI | `GOOGLE_CLOUD_API_KEY`，或 `GOOGLE_CLOUD_PROJECT`（或 `GCLOUD_PROJECT`）+ `GOOGLE_CLOUD_LOCATION` + ADC |
| Mistral | `MISTRAL_API_KEY` |
| Groq | `GROQ_API_KEY` |
| Cerebras | `CEREBRAS_API_KEY` |
| Cloudflare AI Gateway | `CLOUDFLARE_API_KEY` + `CLOUDFLARE_ACCOUNT_ID` + `CLOUDFLARE_GATEWAY_ID` |
| Cloudflare Workers AI | `CLOUDFLARE_API_KEY` + `CLOUDFLARE_ACCOUNT_ID` |
| xAI | `XAI_API_KEY` |
| Fireworks | `FIREWORKS_API_KEY` |
| Together AI | `TOGETHER_API_KEY` |
| Baseten | `BASETEN_API_KEY` |
| OpenRouter | `OPENROUTER_API_KEY` |
| Vercel AI Gateway | `AI_GATEWAY_API_KEY` |
| ZAI Coding Plan (Global) | `ZAI_API_KEY` |
| ZAI Coding Plan (China) | `ZAI_CODING_CN_API_KEY` |
| MiniMax (Global) | `MINIMAX_API_KEY` |
| MiniMax (China) | `MINIMAX_CN_API_KEY` |
| Moonshot AI / Moonshot AI (China) | `MOONSHOT_API_KEY` |
| Hugging Face | `HF_TOKEN` |
| OpenCode Zen / OpenCode Go | `OPENCODE_API_KEY` |
| Kimi For Coding | `KIMI_API_KEY` |
| Meta | `META_API_KEY` |
| Qwen Token Plan (Team) | `QWEN_TOKEN_PLAN_TEAM_API_KEY` |
| Qwen Token Plan (Individual) | `QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY` |
| Qwen Token Plan (Team, China) | `QWEN_TOKEN_PLAN_TEAM_CN_API_KEY` |
| Qwen Token Plan (Individual, China) | `QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY` |
| Xiaomi MiMo (API billing) | `XIAOMI_API_KEY` |
| Xiaomi MiMo Token Plan (China) | `XIAOMI_TOKEN_PLAN_CN_API_KEY` |
| Xiaomi MiMo Token Plan (Amsterdam) | `XIAOMI_TOKEN_PLAN_AMS_API_KEY` |
| Xiaomi MiMo Token Plan (Singapore) | `XIAOMI_TOKEN_PLAN_SGP_API_KEY` |
| GitHub Copilot | `COPILOT_GITHUB_TOKEN` |

Qwen Token Plan 在每个区域都有团队版和个人版两个 provider，各自只提供该订阅文档里列出的模型。设置你所订阅方案对应的 key 变量即可。已存储的凭据仍然是按 provider 区分的，所以请把 key 保存在你注册的那个 provider ID 下。

Amazon Bedrock 会解析环境中的 AWS 凭据（`AWS_PROFILE`、访问密钥对、`AWS_BEARER_TOKEN_BEDROCK`、ECS 任务角色、Web 身份 token）；它自己的登录流程支持 bearer token、AWS profile 和已有的凭据链。Vertex AI 要么解析显式的 key，要么解析 gcloud 的应用默认凭据（ADC）加上项目和区域；它自己的登录流程支持 API key、ADC 和服务账号文件。

## 工具

工具让 LLM 能够和外部系统交互。工具的 `parameters` 是一个 JSON Schema 对象：可以用 `@earendil-works/pi-schema` 的构造函数来写（还能通过它的 `Static` 为参数提供类型），可以用 TypeBox，也可以手写。`validateToolCall()` 和 `validateToolArguments()` 用 pi-schema 做校验，校验前会先对类型宽松的参数做强制转换（数字字符串、`"true"`、本该是数组却只给了单个值、省略的可选属性给了 `null`）。schema 是普通的 JSON，所以能和上下文的其余部分一起序列化。

### 定义工具

```typescript
import { type Tool, StringEnum } from '@earendil-works/pi-ai';
import { arr, obj, str } from '@earendil-works/pi-schema';

// 用 pi-schema 的构造函数定义工具参数
const weatherTool: Tool = {
  name: 'get_weather',
  description: 'Get current weather for a location',
  parameters: obj({
    location: str({ description: 'City name or coordinates' }),
    units: StringEnum(['celsius', 'fahrenheit'], { default: 'celsius' })
  })
};

// 注意：StringEnum 生成 { type: "string", enum: [...] }，所有 provider 都接受这种写法，
// 包括会拒绝 anyOf/const 模式的 Google

const bookMeetingTool: Tool = {
  name: 'book_meeting',
  description: 'Schedule a meeting',
  parameters: obj({
    title: str({ minLength: 1 }),
    startTime: str({ format: 'date-time' }),
    endTime: str({ format: 'date-time' }),
    attendees: arr(str({ format: 'email' }), { minItems: 1 })
  })
};
```

### 工具的约束采样

工具可以选择启用 provider 端的约束采样（constrained sampling）。对于 JSON Schema 工具，`strict: 'prefer'` 在 provider 支持时使用 provider 端的严格 schema 约束，不支持时退回普通的工具调用。`strict: 'require'` 则在当前 provider 或模型无法满足时让请求失败。设置 `constrainedSampling: false` 表示显式不启用，效果和不写这个字段一样。

```typescript
const strictTool: Tool = {
  name: 'edit_file',
  description: 'Edit a file',
  parameters: obj({ path: str(), content: str() }), // obj() 是封闭的：additionalProperties: false
  constrainedSampling: { type: 'json_schema', strict: 'prefer' }
};
```

严格的 JSON Schema 约束采样支持以下场景：OpenAI、Anthropic、受支持的 Amazon Bedrock Converse 模型、Mistral，以及通过 Google Generative AI 和 Vertex 适配器调用的 Gemini 3 工具调用。Google 使用 `VALIDATED` 函数调用模式（显式要求时用 `ANY`）；更早的 Gemini 版本不强制必填参数，所以对 `strict: 'prefer'` 会退回普通调用，对 `strict: 'require'` 会拒绝。Bedrock 的严格工具能力是根据模型的结构化输出元数据生成的；自定义的 Bedrock 模型可以覆盖 `compat.supportsStrictMode`。

OpenAI Responses 和 Chat Completions 还可以发出受语法约束的自定义工具，支持 OpenAI Lark 和正则两种语法变体。如果同时提供了多个 OpenAI 变体，Lark 优先于正则。当前模型支持语法工具时，语法约束才会生效；否则工具会退回普通的函数/JSON Schema 处理方式。语法工具能力属于模型元数据：生成的模型目录会为那些透传 OpenAI 自定义工具的端点（OpenAI、OpenAI Codex、Azure OpenAI Responses、GitHub Copilot、opencode 和 Cloudflare AI Gateway）上的 GPT-5 及以上模型设置 `compat.supportsOpenAIGrammarTools`。OpenAI 对 GPT-5 之前的模型会拒绝 `type: "custom"` 工具，而会规范化工具 schema 的网关（例如 OpenRouter）会把它们弄坏，所以其他地方都不开启这个标志。自定义模型定义可以通过 `compat` 选择开启。支持语法的模型会拒绝没有任何非空、受支持变体的语法配置。原生语法工具的参数 schema 必须是对象，并且恰好有一个必填的字符串属性：

```typescript
const patchTool: Tool = {
  name: 'apply_patch',
  description: 'Apply a patch',
  parameters: obj({ input: str() }),
  constrainedSampling: {
    type: 'grammar',
    variants: {
      openai_lark: 'start: /.+/s'
    }
  }
};
```

### 处理工具调用

工具结果使用内容块，可以同时包含文本和图片：

```typescript
import { readFileSync } from 'fs';

const context: Context = {
  messages: [{ role: 'user', content: 'What is the weather in London?', timestamp: Date.now() }],
  tools: [weatherTool]
};

const response = await models.complete(model, context);

// 检查回复里的工具调用
for (const block of response.content) {
  if (block.type === 'toolCall') {
    // 用这些参数执行你的工具
    // 参数校验见"校验工具参数"一节
    const result = await executeWeatherApi(block.arguments);

    // 加入一条文本内容的工具结果
    context.messages.push({
      role: 'toolResult',
      toolCallId: block.id,
      toolName: block.name,
      content: [{ type: 'text', text: JSON.stringify(result) }],
      isError: false,
      timestamp: Date.now()
    });
  }
}

// 工具结果也可以包含图片（供支持视觉的模型使用）
const imageBuffer = readFileSync('chart.png');
context.messages.push({
  role: 'toolResult',
  toolCallId: 'tool_xyz',
  toolName: 'generate_chart',
  content: [
    { type: 'text', text: 'Generated chart showing temperature trends' },
    { type: 'image', data: imageBuffer.toString('base64'), mimeType: 'image/png' }
  ],
  isError: false,
  timestamp: Date.now()
});
```

### 用残缺 JSON 流式处理工具调用

流式输出期间，工具调用的参数会随着到达逐步解析。这样在完整参数到齐之前，UI 就能实时更新：

```typescript
const s = models.stream(model, context);

for await (const event of s) {
  if (event.type === 'toolcall_delta') {
    const toolCall = event.partial.content[event.contentIndex];

    // 流式输出期间，toolCall.arguments 是部分解析的 JSON
    // 这样 UI 可以逐步更新
    if (toolCall.type === 'toolCall' && toolCall.arguments) {
      // 要做防御性处理：参数可能不完整
      // 例子：即使内容还没到齐，也先显示正在写入的文件路径
      if (toolCall.name === 'write_file' && toolCall.arguments.path) {
        console.log(`Writing to: ${toolCall.arguments.path}`);

        // content 可能只有一部分，也可能还没有
        if (toolCall.arguments.content) {
          console.log(`Content preview: ${toolCall.arguments.content.substring(0, 100)}...`);
        }
      }
    }
  }

  if (event.type === 'toolcall_end') {
    // 到这里 toolCall.arguments 已经完整（但还没有校验）
    const toolCall = event.toolCall;
    console.log(`Tool completed: ${toolCall.name}`, toolCall.arguments);
  }
}
```

**关于不完整工具参数的重要说明：**
- 在 `toolcall_delta` 事件期间，`arguments` 是对残缺 JSON 尽力解析的结果
- 字段可能缺失或不完整——使用前一定要先检查是否存在
- 字符串值可能在单词中间被截断
- 数组可能不完整
- 嵌套对象可能只填了一部分
- `arguments` 至少是一个空对象 `{}`，绝不会是 `undefined`
- Google provider 不支持函数调用的流式输出。你只会收到一个带完整参数的 `toolcall_delta` 事件。

### 校验工具参数

自己实现工具执行循环时，在把参数交给工具之前，用 `validateToolCall` 校验参数。它用 pi-schema 对类型宽松的参数做强制转换（`compile(schema, { coerce: true }).parse()`），返回转换后的参数；校验失败时抛出一个错误，里面列出 pi-schema 的错误（`path: message`），后面附上它收到的参数：

```typescript
import { validateToolCall, type Tool } from '@earendil-works/pi-ai';

const tools: Tool[] = [weatherTool, calculatorTool];
const s = models.stream(model, { messages, tools });

for await (const event of s) {
  if (event.type === 'toolcall_end') {
    const toolCall = event.toolCall;

    try {
      // 按工具的 schema 校验参数（参数无效时抛出异常）
      const validatedArgs = validateToolCall(tools, toolCall);
      const result = await executeMyTool(toolCall.name, validatedArgs);
      // ……把工具结果加入上下文
    } catch (error) {
      // 校验失败——把错误作为工具结果返回，让模型可以重试
      context.messages.push({
        role: 'toolResult',
        toolCallId: toolCall.id,
        toolName: toolCall.name,
        content: [{ type: 'text', text: error.message }],
        isError: true,
        timestamp: Date.now()
      });
    }
  }
}
```

### 完整的事件参考

成功的生成遵循 `start → updates* → done`。生成开始之后的失败遵循 `start → updates* → error`。请求准备阶段可能在生成开始之前就失败，这时流里只有 `error`；在 `start` 之前出现 `done` 和更新事件都是不合法的。缺少请求鉴权时，直接调用 API 的 `streamSimple()` 会同步抛出异常。

每个非终止事件的 `partial` 都是共享的、实时的"到目前为止的回复"。它刻意不是事件发生时的快照：随着生成推进，provider 可能会修改同一条消息和同一些内容块，即使较早的事件还在流的队列里等着。所以要在处理事件时查看它，而不要把它当作历史状态保存下来。文本块和普通的 thinking 块在发出 `*_start` 事件时是空的，之后只通过对应的 `*_delta` 事件增长，直到权威的 `*_end`；被隐去的（redacted）thinking 可能在开始时就是完整的，并且不发出任何增量。`toolcall_start` 时的工具调用参数因 provider 而异；后续的 JSON 更新由 `toolcall_delta` 携带。

生成 assistant 消息期间发出的所有流式事件：

| 事件类型 | 说明 | 关键属性 |
|------------|-------------|----------------|
| `start` | 流开始 | `partial`：assistant 消息的初始结构 |
| `text_start` | 文本块开始 | `contentIndex`：在 content 数组中的位置 |
| `text_delta` | 收到一段文本 | `delta`：新文本，`contentIndex`：位置 |
| `text_end` | 文本块结束 | `content`：完整文本，`contentIndex`：位置 |
| `thinking_start` | thinking 块开始 | `contentIndex`：在 content 数组中的位置 |
| `thinking_delta` | 收到一段 thinking | `delta`：新文本，`contentIndex`：位置 |
| `thinking_end` | thinking 块结束 | `content`：完整的 thinking，`contentIndex`：位置 |
| `toolcall_start` | 工具调用开始 | `contentIndex`：在 content 数组中的位置 |
| `toolcall_delta` | 工具参数流式到达 | `delta`：一段 JSON，`partial.content[contentIndex].arguments`：部分解析的参数 |
| `toolcall_end` | 工具调用结束 | `toolCall`：完整但未经 schema 校验的工具调用，带 `id`、`name`、`arguments` |
| `done` | 流结束 | `reason`：停止原因（"stop"、"length"、"toolUse"），`message`：最终的 assistant 消息 |
| `error` | 发生错误 | `reason`：错误类型（"error" 或 "aborted"），`error`：带有部分内容的 AssistantMessage |

不同内容块的流式事件不保证是连续的。provider 可能在同一个上游数据块里同时发出文本、thinking 和工具调用的增量，pi 也可能把对应的事件交错地发出，例如 `text_start`、`text_delta`、`toolcall_start`、`text_delta`、`toolcall_delta`。消费方必须用 `contentIndex` 把每个 delta/end 事件和它所属的块对应起来，不能假设一个块的 `*_start`/`*_delta`/`*_end` 序列不会被其他块的事件打断。

## 图像输入

有视觉能力的模型可以处理图像。可以通过 `input` 属性检查模型是否支持图像。如果把图像传给不支持视觉的模型，它们会被悄悄忽略。

```typescript
import { readFileSync } from 'fs';

const model = models.getModel('openai', 'gpt-4o-mini')!;

// 检查模型是否支持图像
if (model.input.includes('image')) {
  console.log('Model supports vision');
}

const imageBuffer = readFileSync('image.png');
const base64Image = imageBuffer.toString('base64');

const response = await models.complete(model, {
  messages: [{
    role: 'user',
    content: [
      { type: 'text', text: 'What is in this image?' },
      { type: 'image', data: base64Image, mimeType: 'image/png' }
    ],
    timestamp: Date.now()
  }]
});

// 读取回复
for (const block of response.content) {
  if (block.type === 'text') {
    console.log(block.text);
  }
}
```

## 图像生成

图像模型和聊天模型在同一个 `Models` 集合里、同一个 `Provider` 上，所以每个 provider 一份凭据就能同时覆盖两者。它们的类型是 `ImageModel`，带 `type: "image"`，通过 `generateImages()` 使用。这是一个一次性的 API：等待 provider 的回复，然后返回最终的 `AssistantImages` 结果。不要对它们使用聊天/流式 API；`stream()` 会拒绝图像模型。

### 基本的图像生成

```typescript
import { builtinModels } from '@earendil-works/pi-ai/providers/all';

const models = builtinModels();

const model = models.getModelOfType('image', 'openrouter', 'google/gemini-2.5-flash-image')!;

// 鉴权由 provider 解析（这里是 OPENROUTER_API_KEY）；显式传入的 apiKey 优先
const result = await models.generateImages(model, {
  input: [{ type: 'text', text: 'Generate a red circle on a plain white background.' }]
});

for (const block of result.output) {
  if (block.type === 'text') {
    console.log(block.text);
  } else if (block.type === 'image') {
    console.log(block.mimeType);
    console.log(block.data.substring(0, 32));
  }
}
```

`generateImages()` 只接受 `ImageModel`。如果一个上游模型同时支持聊天和图像生成，模型目录里会有 provider 和 ID 都相同的两个条目：`getModel()` 返回它的聊天操作，`getModelOfType('image', ...)` 返回它的图像操作。失败时它不会以异常拒绝，而是返回一个 `stopReason: "error"` 的 `AssistantImages`，包括 provider 不存在、没有配置鉴权、provider 没有图像实现等情况。

provider 通过 [`createProvider()`](#createprovider) 的 `images` 选项声明对图像的支持：这是一个从 `model.api` 到实现（带 `generateImages()`）的映射。图像模型和聊天模型放在同一个 `models` 列表里。有 `images` 时 `api` 就变成可选的，所以一个只做图像的 provider 就是一个没有聊天模型的 provider：

```typescript
import { createProvider, envApiKeyAuth } from '@earendil-works/pi-ai';

const pixels = createProvider({
  id: 'pixels',
  auth: { apiKey: envApiKeyAuth('Pixels API key', ['PIXELS_API_KEY']) },
  models: [{
    type: 'image',
    id: 'flux-pro',
    name: 'FLUX Pro',
    api: 'pixels-images',
    provider: 'pixels',
    baseUrl: 'https://api.pixels.test/v1',
    input: ['text'],
    output: ['image'],
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
  }],
  images: {
    'pixels-images': { generateImages: async (model, context, options) => { /* ... */ } },
  },
});
models.setProvider(pixels);
```

旧的全局 API（`getImageModel()` / `getImageModels()` / `getImageProviders()` / `generateImages()`）在 [compat 入口](#从旧的全局-api-迁移)上仍然可用：

```typescript
import { getImageModel, generateImages } from '@earendil-works/pi-ai/compat';

const model = getImageModel('openrouter', 'google/gemini-2.5-flash-image');
const result = await generateImages(model, {
  input: [{ type: 'text', text: 'Generate a red circle on a plain white background.' }]
}, {
  apiKey: process.env.OPENROUTER_API_KEY
});
```

有些模型也支持图像输入：

```typescript
import { readFileSync } from 'fs';

const imageBuffer = readFileSync('input.png');
const result = await models.generateImages(model, {
  input: [
    { type: 'text', text: 'Create a variation of this image with a blue background.' },
    { type: 'image', data: imageBuffer.toString('base64'), mimeType: 'image/png' }
  ]
});
```

在模型元数据上检查能力：

```typescript
console.log(model.input);  // ['text'] 或 ['text', 'image']
console.log(model.output); // ['image'] 或 ['image', 'text']
```

### 说明与限制

- 图像模型和聊天模型共用 `Models` 和 `Provider`；用 `getModelsOfType('image')` 列出它们，用 `generateImages()` 运行它们，永远不要用聊天/流式 API。
- 图像生成模型不参与工具调用。
- 输出在 `AssistantImages.output` 里返回，可以同时包含 base64 编码的 `ImageContent` 块和 `TextContent` 块。
- 有些模型只返回图像，有些返回图像加文本。查看 `model.output`。
- 有些模型接受图像输入，有些只能文生图。查看 `model.input`。
- 和流式 API 一样，图像生成支持 `apiKey`、`signal`、`headers`、`onPayload`、`onResponse` 等选项，结果里可能包含 `stopReason`、`responseId` 和 `usage`。
- 如果想让模型在对话中分析图像或调用工具，请用常规的聊天 API，并选一个支持图像输入的模型。
- 目前只有一个 provider（OpenRouter）提供图像生成。

## 分类

分类器模型读取结构化的 JSON 状态（可选地加上图像），并回答一个或多个带类型的问题。它们不使用聊天或图像生成 API。TypeSafe 的 Jev 模型、Cloudflare 的 Clef 模型、OpenAI 的 GPT-6 Luna 和 Microsoft-Decision-1 可以通过下面这些内置 provider 使用：

| Provider | 模型 ID | 鉴权 |
| --- | --- | --- |
| `typesafe` | `jev-latest` | `TYPESAFE_API_KEY` |
| `openrouter` | `typesafe/jev-1.13`, `typesafe/jev-1.14`, `~typesafe/jev-latest`, `cloudflare/clef`, `cloudflare/clef-flash`, `cloudflare/clef-omni` | `OPENROUTER_API_KEY` 或 OpenRouter OAuth |
| `cloudflare-workers-ai` | `typesafe/jev`, `typesafe/jev-1.14.0`, `@cf/cloudflare/clef`, `@cf/cloudflare/clef-flash`, `@cf/cloudflare/clef-omni` | `CLOUDFLARE_API_KEY` 和 `CLOUDFLARE_ACCOUNT_ID` |
| `vercel-ai-gateway` | `typesafe-ai/jev` | `AI_GATEWAY_API_KEY` |
| `opencode` | `jev-1.13`, `jev-1.13-free` | `OPENCODE_API_KEY` |
| `openai` | `gpt-6-luna` | `OPENAI_API_KEY` |
| `github-copilot` | `microsoft-decision-1` | `COPILOT_GITHUB_TOKEN` 或 GitHub Copilot OAuth |

```typescript
import { builtinModels } from '@earendil-works/pi-ai/providers/all';

const models = builtinModels();
const model = models.getModelOfType('classifier', 'typesafe', 'jev-latest')!;
const result = await models.classify(model, {
  state: { message: 'The change works perfectly, thanks.' },
  questions: {
    category: {
      type: 'choice',
      instructions: 'Classify the message.',
      criteria: {
        approval: 'The user approves of the result',
        correction: 'The user requests a correction'
      }
    },
    satisfaction: {
      type: 'score',
      instructions: 'Score user satisfaction.',
      criteria: ['dissatisfied', 'neutral', 'satisfied']
    },
    approved: {
      type: 'bool',
      instructions: 'Does the user approve?',
      criteria: { true: 'Approval', false: 'No approval' }
    }
  }
});

console.log(result.answers);
```

公开的接口约定使用 `bool` 问题和 `{ type: "bool", probability }` 形式的答案。TypeSafe 适配器负责把它们和自己线上格式里的 `noul` 表示相互转换。和图像生成一样，遇到 provider、鉴权或回复方面的错误时，`classify()` 不会以异常拒绝，而是返回一个 `stopReason: "error"` 的结果。

当服务报告了 token 数时，`result.usage` 会带上它们，以及按模型目录单价算出的费用，形状和聊天消息的 `Usage` 相同。所有 System One 服务都会报告 token 数；即使请求得到的是格式错误的答案，也会保留它的用量。本地分类器（比如 `llama-cpp-classify`）不报告用量。

`ClassifierOptions.temperature` 会在归一化之前把答案的 logits 除以给定的值；大于 1 的值会让分布更平缓。无法应用它的 API（比如 System One 和 OpenAI Decisions）会忽略它。

`ClassifierContext.images` 存放和状态一起判断的图像块（`{ type: "image", data, mimeType }`）。只有 `input` 包含 `"image"` 的模型才接受它们；对其他模型，`classify()` 返回一个错误结果。

### System One 的图像

System One 服务接受三种形式的图像。模型的 `compat.imageInput` 选择用哪种形式（`"assets"`、`"images"` 或 `"state-image-urls"`），`compat.sendImageOptInHeader` 控制 TypeSafe 的启用头：

- **TypeSafe**（`typesafe`，以及 Workers AI 上的 Jev）以 `assets` 的形式接受 PNG 和 JPEG 图像：`{ "<image-1>": { type: "image", format: "png", data_base64 } }`。每个 asset 都必须在请求里被引用，所以状态以 `["<image-1>", ..., state]` 的形式发送。在 TypeSafe 自己的 API 上，图像功能还是实验性的，需要 `TypeSafe-Danger-Zone-Images: true` 头，API 会在带图像的请求里发送这个头。
- **Workers AI 上的 Clef** 接受最多四张 PNG、JPEG 或 WebP 图像，形式是一个由 data URL 组成的 `images` 列表，和原样不变的状态放在一起。
- **OpenRouter** 以 `{ type: "image_url", image_url: { url } }` 片段的形式接受图像，放在状态之前：`[part, ..., state]`。它也会回应带 `assets` 的请求，但会丢掉其中的图像，并且不报错。

内置模型目录的条目都显式设置了 `compat`，所以即使 `baseUrl` 指向代理，它们也保持各自的形式。对没有设置它的模型，API 会自动检测形式：provider 是 `openrouter` 或 `baseUrl` 包含 `openrouter.ai` 时用 OpenRouter 的形式；模型 ID 以 `@cf/cloudflare/clef` 开头时用 Clef 的形式；其他情况用 TypeSafe 的形式并带上启用头。通过代理访问 OpenRouter 的自定义 provider 两个检查都匹配不上，所以必须设置 `compat.imageInput: "state-image-urls"` 和 `compat.sendImageOptInHeader: false`，否则 OpenRouter 会丢掉它的图像。

Vercel AI Gateway 和 OpenCode 列出的 Jev 模型只支持文本输入。

### OpenAI Decisions

`openai-decisions` API 调用 OpenAI 的 [Decisions API](https://developers.openai.com/api/docs/guides/decisions)（`POST /v1/decisions`）。GPT-6 Luna 是它唯一的模型。状态以 JSON 文本的形式发送；带图像时，输入是一条 user 消息，先放状态，后面跟着以 data URL 形式给出的图像（最多 128 张）。`choice` 和 `score` 问题对应 Decisions 里同名的类型。`bool` 问题会变成 `predicate` 问题；predicate 没有 criteria 字段，所以 true 和 false 的含义会被追加到 instructions 里。如果 OpenAI 拒绝回答某个问题，整个结果就是错误。用量只报告输入 token，按目录的输入单价乘以 OpenAI 的长上下文系数计费。

这个端点需要 OpenAI 的 API key；用 ChatGPT 登录得到的凭据会被拒绝，所以 `openai` provider 在使用 OAuth 时，会在 `getAvailableOfType('classifier')` 里隐藏 `gpt-6-luna`。API 会拒绝超过 922K token 的输入，但运行超过约五秒的请求（目前大约是输入超过 600K token 时）会以网关超时（504）失败。

### llama.cpp 上的聊天模型

llama.cpp 也通过 `/v1/systemone` 原生提供决策模型，比如 Julia-1 或 Kev。从 llama.cpp 0.6.0 起，对于这些模型，`GET /models` 会在模型的 `architecture.output_modalities` 里列出 `decisions`。它们使用 `typesafe-system-one` API，以服务器的 `/v1` URL 作为 `baseUrl`（例如 `http://127.0.0.1:9931/v1`）；需要提供一个 `apiKey`，不过除非 llama.cpp 启动时带了 `--api-key`，否则它会被忽略。`llama-cpp-classify` API 是给聊天模型用的后备方案。

`llama-cpp-classify` API 把 llama.cpp 的 `llama-server` 提供的聊天模型变成一个分类器。每个问题变成一个聊天提示词：状态、这次请求的所有问题、再一次状态，最后是这个问题本身，答案用单个 token 的标签表示（选择题用字母，bool 用 `Yes`/`No`，评分用数字）。直到最后一个问题之前的提示词部分，在同一次请求的所有问题之间是共享的，所以服务器的提示词缓存每次请求只需要处理一次状态。服务器返回下一个 token 的对数概率，答案就是对各标签 token 做 softmax 的结果。选择题最多支持 62 个选项，评分最多支持 10 个等级。模型的 `baseUrl` 是服务器 URL，末尾的 `/v1` 会被忽略。在路由模式下，模型 ID 用来选择模型。

```typescript
import { createProvider } from '@earendil-works/pi-ai';
import { llamaCppClassifyApi } from '@earendil-works/pi-ai/api/llama-cpp-classify.lazy';

const provider = createProvider({
  id: 'local-llama',
  auth: { apiKey: { name: 'llama.cpp', resolve: async () => ({ auth: {} }) } },
  models: [{
    type: 'classifier',
    id: 'qwen3-4b',
    name: 'Qwen3 4B',
    api: 'llama-cpp-classify',
    provider: 'local-llama',
    baseUrl: 'http://127.0.0.1:9931',
    input: ['text'],
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    contextWindow: 32768
  }],
  classifiers: { 'llama-cpp-classify': llamaCppClassifyApi() }
});
```

原始的标签概率通常过于自信；传入大于 1 的 `temperature` 可以让它们缓和一些。

自定义 provider 按 API ID 注册分类器模型和实现：

```typescript
createProvider({
  id: 'classifier-service',
  auth,
  models: [model],
  classifiers: {
    'classifier-api': { classify: async (model, context, options) => result }
  }
});
```

## 思考/推理

很多模型支持思考/推理能力，可以展示它们内部的思考过程。可以通过 `reasoning` 属性检查模型是否支持推理。如果把推理选项传给不支持推理的模型，它们会被悄悄忽略。

### 统一接口（streamSimple/completeSimple）

```typescript
// 各家 provider 的很多模型都支持思考/推理
const model = models.getModel('anthropic', 'claude-sonnet-4-5')!;
// 或 models.getModel('openai', 'gpt-5-mini');
// 或 models.getModel('google', 'gemini-2.5-flash');
// 或 models.getModel('xai', 'grok-4.7');

// 检查模型是否支持推理
if (model.reasoning) {
  console.log('Model supports reasoning/thinking');
}

// 使用简化的 reasoning 选项
const response = await models.completeSimple(model, {
  messages: [{ role: 'user', content: 'Solve: 2x + 5 = 13', timestamp: Date.now() }]
}, {
  reasoning: 'medium'  // 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
});

// 读取 thinking 块和文本块
for (const block of response.content) {
  if (block.type === 'thinking') {
    console.log('Thinking:', block.thinking);
  } else if (block.type === 'text') {
    console.log('Response:', block.text);
  }
}
```

`xhigh` 和 `max` 是因模型而异、需要选择开启的档位。用 `getSupportedThinkingLevels(model)` 判断一个具体的模型是否提供这两档；像 GPT-5.6 这样的模型两档都有。

### Provider 专属选项（stream/complete）

`models.stream()`/`complete()` 接受所属 API 的完整选项集。用 `hasApi()` 把动态查找到的模型收窄到它的 API，以获得完整的选项类型：

```typescript
import { hasApi } from '@earendil-works/pi-ai';

// OpenAI 推理（o1、o3、gpt-5）
const openaiModel = models.getModel('openai', 'gpt-5-mini')!;
if (hasApi(openaiModel, 'openai-responses')) {
  await models.complete(openaiModel, context, {
    reasoningEffort: 'medium',
    reasoningSummary: 'detailed'  // 仅限 OpenAI Responses API
  });
}

// Anthropic 思考
const anthropicModel = models.getModel('anthropic', 'claude-sonnet-4-5')!;
if (hasApi(anthropicModel, 'anthropic-messages')) {
  await models.complete(anthropicModel, context, {
    thinkingEnabled: true,
    thinkingBudgetTokens: 8192  // 可选的 token 上限
  });
}

// Google Gemini 思考
const googleModel = models.getModel('google', 'gemini-2.5-flash')!;
if (hasApi(googleModel, 'google-generative-ai')) {
  await models.complete(googleModel, context, {
    thinking: {
      enabled: true,
      budgetTokens: 8192  // -1 表示动态，0 表示关闭
    }
  });
}
```

### 流式输出思考内容

流式输出时，思考内容通过专门的事件送达：

```typescript
const s = models.streamSimple(model, context, { reasoning: 'high' });

for await (const event of s) {
  switch (event.type) {
    case 'thinking_start':
      console.log('[Model started thinking]');
      break;
    case 'thinking_delta':
      process.stdout.write(event.delta);  // 流式输出思考内容
      break;
    case 'thinking_end':
      console.log('\n[Thinking complete]');
      break;
  }
}
```

## 停止原因

每个 `AssistantMessage` 都有一个 `stopReason` 字段，表示生成是怎么结束的：

- `"pending"`——只出现在尚未完成的消息里，表示还不知道停止原因会是什么
- `"stop"`——这是模型在这一轮产出的最后一条消息
- `"length"`——输出达到了最大 token 上限
- `"toolUse"`——模型在调用工具，等待工具结果
- `"error"`——生成过程中发生了错误
- `"aborted"`——请求通过 abort 信号被取消了

`AssistantMessage` 还可能带有 `responseId`，即底层 API 提供的、因 provider 而异的上游回复或消息标识。不要假设所有 provider 都一定有它。

## 遥测

通过 `telemetry` 传入一个显式的父 span（`TelemetrySpan`，而不是适配器）；不传时使用什么都不做的空 span：

```typescript
import { InMemoryTelemetryContext } from '@earendil-works/pi-telemetry';

const telemetry = new InMemoryTelemetryContext();
await telemetry.startSpan({ name: 'application.turn' }, async (span) => {
  await models.completeSimple(model, context, { telemetry: span });
});
```

`Models.stream()` 和 `streamSimple()` 会创建 `pi.ai.request`；`streamDeferred()` 每次轮询创建一个 `pi.ai.poll`。它们对应的 complete 辅助函数使用同样的 span。这些 span 包含鉴权和准备阶段，在得到终止结果时结束，并且不要求调用方消费事件。直接调用 provider 或 API 不会被埋点。

`AI_TELEMETRY_SCHEMA` 从根模块和 `@earendil-works/pi-ai/models` 导出，定义了 Pi 自己的、带类型的词汇表：

- 开始时的属性：`provider`、`api`、`model`，以及只在 `options.reasoning` 是字符串时才有的 `reasoning`。provider 原生的推理对象会被忽略。
- 结束时的属性：`stop`、`usage.input`、`usage.output`、`usage.cache_read`、`usage.cache_write`、`cost.total`，以及可选的 `response.id`。`stop: "error"` 会把状态设为错误，附上固定的分类 `provider_error`，以及截断到 500 个字符的 `AssistantMessage.errorMessage`（没有时为空）。取消时状态保持 `ok`，并带上 `stop: "aborted"`。
- `pi.ai.first_chunk` 标记第一个规范化后的事件，包括准备阶段的错误。每个完成的文本、thinking 或工具调用块都会发出 `pi.ai.block`，带 `type`、`index` 和 `chars`；只有工具调用会带 `tool`。字符数用 JavaScript 字符串长度计算；工具的字符数是各参数增量长度之和，不会序列化参数。

当 `options.telemetry.metrics` 可用时，同样的请求还会记录指标：

| 指标 | 单位 | 属性 |
| --- | --- | --- |
| `pi.ai.request.duration` | `ms` | `provider`, `model`, `stop` |
| `pi.ai.first_chunk.duration` | `ms` | `provider`, `model` |
| `pi.ai.tokens` | `token` | `provider`, `model`, `kind` (`input`, `output`, `cache_read`, `cache_write`) |
| `pi.ai.cost` | `USD` | `provider`, `model` |

时长用 `performance.now()` 计算。处于等待中或延迟状态的轮询不计入 token 和费用；最终完成或出错的轮询才计入。没有指标能力的父 span 仍然有效，只是不记录指标。由适配器创建的 span 带有和它的根相同的可选指标能力和传播能力。

遥测不会在属性或事件里记录提示词、生成的文本、推理内容或参数。错误状态最多包含 500 个字符的 provider 错误文本，其中可能有敏感数据；请相应地制定导出策略。遥测只是观察现有的转发路径，不会额外增加流的消费者，也不会为每个增量产生事件。回复标识和错误信息永远不会成为指标的属性。

## 错误处理

流返回之后，请求失败永远不会抛出异常：当请求以错误结束时（包括中断和工具调用校验错误），流式 API 会发出一个 error 事件，最终消息里带有详细信息。准备阶段的失败可能只发出 `error` 而没有 `start`；生成开始之后的失败会依次发出 `start`、已经观察到的更新，然后是 `error`。缺少请求鉴权时，直接调用 API 的 `streamSimple()` 会同步抛出异常：

```typescript
// 流式处理中
for await (const event of s) {
  if (event.type === 'error') {
    // event.reason 是 "error" 或 "aborted"
    // event.error 是带有部分内容的 AssistantMessage
    console.error(`Error (${event.reason}):`, event.error.errorMessage);
    console.log('Partial content:', event.error.content);
  }
}

// 最终消息里会有错误详情
const message = await s.result();
if (message.stopReason === 'error' || message.stopReason === 'aborted') {
  console.error('Request failed:', message.errorMessage);
  // message.content 包含出错之前已经收到的部分内容
  // message.usage 包含部分的 token 数和费用
}
```

使用 provider 集合时，鉴权失败（OAuth 刷新失败、provider 不存在）会表现为一个 `stopReason: "error"` 的流错误。而直接调用 API 的 `streamSimple()` 在缺少必需的鉴权时，会同步抛出异常。

### 中断请求

abort 信号让你可以取消正在进行的请求。被中断的请求 `stopReason === 'aborted'`：

```typescript
const controller = new AbortController();

// 2 秒后中断
setTimeout(() => controller.abort(), 2000);

const s = models.stream(model, {
  messages: [{ role: 'user', content: 'Write a long story', timestamp: Date.now() }]
}, {
  signal: controller.signal
});

for await (const event of s) {
  if (event.type === 'text_delta') {
    process.stdout.write(event.delta);
  } else if (event.type === 'error') {
    // event.reason 告诉你这是 "error" 还是 "aborted"
    console.log(`${event.reason === 'aborted' ? 'Aborted' : 'Error'}:`, event.error.errorMessage);
  }
}

// 取得结果（如果被中断，可能只有一部分）
const response = await s.result();
if (response.stopReason === 'aborted') {
  console.log('Request was aborted:', response.errorMessage);
  console.log('Partial content received:', response.content);
  console.log('Tokens used:', response.usage);
}
```

### 中断后继续

被中断的消息可以加入对话上下文，在后续请求里继续：

```typescript
const context = {
  messages: [
    { role: 'user', content: 'Explain quantum computing in detail', timestamp: Date.now() }
  ]
};

// 第一次请求在 2 秒后被中断
const controller1 = new AbortController();
setTimeout(() => controller1.abort(), 2000);

const partial = await models.complete(model, context, { signal: controller1.signal });

// 把部分回复加入上下文
context.messages.push(partial);
context.messages.push({ role: 'user', content: 'Please continue', timestamp: Date.now() });

// 继续对话
const continuation = await models.complete(model, context);
```

### 调试发给 Provider 的请求体

用 `onPayload` 回调查看发给 provider 的请求体。排查请求格式问题或 provider 的校验错误时很有用。

```typescript
const response = await models.complete(model, context, {
  onPayload: (payload) => {
    console.log('Provider payload:', JSON.stringify(payload, null, 2));
  }
});
```

`stream`、`complete`、`streamSimple` 和 `completeSimple` 都支持这个回调。

### 观察 Provider 的原始流事件

用 `onProviderStreamEvent` 查看 Pi 没有放进 `AssistantMessage` 的、provider 特有的字段。回调收到的是适配器在 Pi 规范化之前拿到的、已经解析好的事件。请把事件当作只读的，因为修改它可能会影响规范化。它不保证是原始的 HTTP 字节或 SSE 帧。

```typescript
const openRouterModel = models.getModel('openrouter', 'openrouter/auto')!;
const response = await models.complete(openRouterModel, context, {
  headers: { "X-OpenRouter-Metadata": "enabled" },
  onProviderStreamEvent: (data) => {
    const chunk = data as Record<string, unknown>;
    if (chunk.openrouter_metadata) {
      console.log(chunk.openrouter_metadata);
    }
  },
});
```

回调按流的顺序依次被 await，所以慢的回调会拖慢流的消费，回调抛出的异常会让请求失败。基于 SDK 的适配器只能提供 SDK 保留下来的字段。

## 自定义 Provider

### createProvider()

`createProvider()` 由几个部分构建出一个 provider：身份、鉴权、模型列表，以及 API 实现（聊天模型用 `api`，图像生成用 `images`，分类用 `classifiers`；至少要有一个，见 [Image Generation](#图像生成)）。它适用于本地推理服务器、代理，或者任何兼容 OpenAI/Anthropic 的端点：

```typescript
import { createModels, createProvider, envApiKeyAuth, type Model } from '@earendil-works/pi-ai';
import { openAICompletionsApi } from '@earendil-works/pi-ai/api/openai-completions.lazy';

const ollamaModel: Model<'openai-completions'> = {
  id: 'llama-3.1-8b',
  name: 'Llama 3.1 8B (Ollama)',
  api: 'openai-completions',
  provider: 'ollama',
  baseUrl: 'http://localhost:11434/v1',
  reasoning: false,
  input: ['text'],
  cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
  contextWindow: 128000,
  maxTokens: 32000
};

const ollama = createProvider({
  id: 'ollama',
  name: 'Ollama',
  baseUrl: 'http://localhost:11434/v1',
  // 每个 provider 都要声明鉴权；不需要 key 的本地服务器解析为"已配置、无 key"。
  auth: { apiKey: { name: 'Ollama', resolve: async () => ({ auth: {} }) } },
  models: [ollamaModel],
  api: openAICompletionsApi(),
});

const models = createModels();
models.setProvider(ollama);

await models.complete(models.getModel('ollama', 'llama-3.1-8b')!, context);
```

对于需要真实 key 的 provider，`envApiKeyAuth(displayName, envVars)` 提供标准的行为（已存储的凭据优先，其次是第一个已设置的环境变量）：

```typescript
const proxy = createProvider({
  id: 'my-proxy',
  auth: { apiKey: envApiKeyAuth('My proxy API key', ['MY_PROXY_API_KEY']) },
  models: [/* ... */],
  api: openAICompletionsApi(),
});
```

混用多种 API 的 provider 传入一个以 `model.api` 为键的映射；每个模型会分发给它所属 API 的实现：

```typescript
import { anthropicMessagesApi } from '@earendil-works/pi-ai/api/anthropic-messages.lazy';
import { openAIResponsesApi } from '@earendil-works/pi-ai/api/openai-responses.lazy';

const gateway = createProvider({
  id: 'my-gateway',
  auth: { apiKey: envApiKeyAuth('Gateway key', ['GATEWAY_API_KEY']) },
  models: [/* models with api: 'anthropic-messages' or 'openai-responses' */],
  api: {
    'anthropic-messages': anthropicMessagesApi(),
    'openai-responses': openAIResponsesApi(),
  },
});
```

针对整个 provider 的端点或请求变换，应该放在 provider 的 API 实现里：把你作为 `api` 传入的 `ProviderStreams` 包一层，让每个请求在分发之前都经过这个变换。Cloudflare 的 provider 就是这样做的，用解析出的 provider 环境变量填充账号和网关端点里的占位符：

```typescript
function tenantStreams(streams: ProviderStreams): ProviderStreams {
  const withTenant = (model: Model<Api>) => ({ ...model, baseUrl: model.baseUrl.replace('{tenant}', tenantId) });
  return {
    stream: (model, context, options) => streams.stream(withTenant(model), context, options),
    streamSimple: (model, context, options) => streams.streamSimple(withTenant(model), context, options),
  };
}

const tenantGateway = createProvider({
  id: 'tenant-gateway',
  auth: { apiKey: envApiKeyAuth('Gateway key', ['GATEWAY_API_KEY']) },
  models: [/* ... */],
  api: tenantStreams(openAICompletionsApi()),
});
```

动态模型列表使用 `fetchModels`，它可以返回任意类型的模型。`Models.refresh()` 会刷新每个已配置的动态 provider，并把它实际生效的 API key 或刷新后的 OAuth 凭据传给它。`ModelsStore` 负责持久化动态的模型目录；两种存储默认都是内存实现。它的 `read`、`write` 和 `delete` 操作都接受可选的取消选项，`Models` 会把这些等待绑定到 provider 刷新的信号上。

```typescript
const models = createModels({ credentials, modelsStore });
const llamacpp = createProvider({
  id: 'llamacpp',
  auth: { apiKey: { name: 'llama.cpp', resolve: async () => ({ auth: {} }) } },
  models: [],
  fetchModels: async ({ signal }) => fetchModelsFromServer('http://localhost:9931', signal),
  api: openAICompletionsApi(),
});

models.setProvider(llamacpp);
const result = await models.refresh({ signal });
if (result.aborted) console.log('refresh cancelled');
for (const [provider, error] of result.errors) console.error(provider, error);
```

不传可选的信号时，`Models.refresh()` 没有时间限制。provider 总会收到一个具体的 `RefreshModelsContext.signal`，并且在发网络请求和执行其他阻塞操作时必须响应它。如果调用方提供了信号，那么取消之后 `Models.refresh()` 会立即返回 `aborted: true`，即使某个自定义 provider 不配合也一样；但 provider 仍然必须响应信号，才能停止底层的工作。

用 `models.refresh({ providers: ['openrouter'] })` 把工作限制在选定的 provider 上；用 `models.refresh({ allowNetwork: false })` 在不联网的情况下恢复持久化的模型目录；用 `models.refresh({ force: true })` 跳过 provider 的新鲜度检查。读取模型仍然是同步的，返回最近一次恢复或刷新得到的列表。

`createProvider()` 会自动处理动态目录的发布和持久化。手写的 `Provider.refreshModels()` 实现会收到只读的 `context.stored` 快照，并通过 `context.publish({ persist?, update? })` 发布。不写 `persist` 表示不改动存储，传入一个 `ModelsStoreEntry` 表示写入它，传 `persist: null` 表示删除它。`ModelsStoreEntry.models` 包含所有类型的模型。发布会检查代次（generation）；同步的内存目录修改要放在 `update` 里，而不要在发布之前就修改状态。

自定义模型可以带 `headers`（例如位于机器人检测之后的代理）和 `compat` 标志。`Models.getAuth(model)` 会包含这些模型头，流式方法会先合并它们，再合并显式的请求头和 `transformHeaders`。见 [OpenAI Compatibility Settings](#openai-兼容性设置)。

有些兼容 OpenAI 的服务器不认识推理模型使用的 `developer` 角色。对这些 provider，把 `compat.supportsDeveloperRole` 设为 `false`，这样 system prompt 就会以 `system` 消息的形式发送。如果服务器也不支持 `reasoning_effort`，把 `compat.supportsReasoningEffort` 也设为 `false`。这通常适用于 Ollama、vLLM、SGLang 以及类似的兼容 OpenAI 的服务器。

用模型级别的 `thinkingLevelMap` 描述模型特有的思考控制方式。键是 pi 的思考档位（`off`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`）。从标准档位到 `high` 为止，没有列出的档位使用 provider 的默认值；`xhigh` 和 `max` 需要选择开启，必须有一个非 null 的映射条目。字符串值会发给 provider，`null` 表示不支持该档位，映射可以跳过某些档位。

```typescript
const ollamaReasoningModel: Model<'openai-completions'> = {
  id: 'gpt-oss:20b',
  name: 'GPT-OSS 20B (Ollama)',
  api: 'openai-completions',
  provider: 'ollama',
  baseUrl: 'http://localhost:11434/v1',
  reasoning: true,
  input: ['text'],
  cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
  contextWindow: 131072,
  maxTokens: 32000,
  thinkingLevelMap: {
    minimal: null,
    low: null,
    medium: null,
    high: 'high',
    xhigh: null,
  },
  compat: {
    supportsDeveloperRole: false,
    supportsReasoningEffort: false,
  }
};
```

### 直接调用 API 实现

API 实现可以单独导入。每个模块只导出 `stream` 和 `streamSimple`，带有该 API 完整的选项类型。直接调用会绕过 provider 的鉴权和上下文规范化——需要显式传入 `apiKey`，并用 `normalizeContext()` 包一下上下文：

```typescript
import { normalizeContext } from '@earendil-works/pi-ai';
import { stream } from '@earendil-works/pi-ai/api/anthropic-messages';

const s = stream(claudeModel, normalizeContext(context), {
  apiKey: process.env.ANTHROPIC_API_KEY,
  thinkingEnabled: true,
  thinkingBudgetTokens: 2048,
});
```

内置的 API 实现位于 `./api/<api-id>` 下：

| API id | 选项类型 |
|--------|--------------|
| `anthropic-messages` | `AnthropicOptions` |
| `openai-completions` | `OpenAICompletionsOptions` |
| `openai-responses` | `OpenAIResponsesOptions` |
| `openai-codex-responses` | `OpenAICodexResponsesOptions` |
| `azure-openai-responses` | `AzureOpenAIResponsesOptions` |
| `google-generative-ai` | `GoogleOptions` |
| `google-vertex` | `GoogleVertexOptions` |
| `mistral-conversations` | `MistralOptions` |
| `bedrock-converse-stream` | `BedrockOptions` |

导入实现模块会加载它的 SDK。`./api/<id>.lazy` 包装层（provider 工厂用的就是它们）在运行时或打包工具支持动态导入分块时，把加载推迟到第一次请求。旧版本里的原始 API 子路径（`./anthropic`、`./google`、`./mistral`、`./openai-completions`……）已经移除；请使用 `@earendil-works/pi-ai/api/<api-id>`。

**Anthropic 消息线程：** 设置了 `sessionId` 且 `cacheRetention` 不是 `"none"` 时，Anthropic 请求会在服务器端从上一次回复继续（`message-threads-2026-08-12` beta），只发送新的消息。如果请求里更早的部分有任何变化，或者服务器无法继续，就发送完整的请求。token 计数和提示词缓存不受影响。默认只对 `api.anthropic.com` 上的 `anthropic` provider 开启；可以设置 `compat.supportsMessageThreads` 来改变这一点，例如对那些会转发 `thread` 字段的网关。对重复之前请求的请求（比如缓存预热），设置 `disableContinuation: true`。会话结束时调用 `cleanupSessionResources(sessionId)`。

### OpenAI 兼容性设置

很多 provider 都实现了 `openai-completions` API，但彼此之间有细微差别。默认情况下，对于一小批已知的兼容 OpenAI 的 provider（Cerebras、xAI、Chutes、DeepSeek、NVIDIA NIM、Together AI、zAi、OpenCode、Cloudflare Workers AI 等），这个库会根据 `baseUrl` 自动检测兼容性设置。对于自定义代理或未知的端点，可以通过 `compat` 字段覆盖这些设置。对于 `openai-responses` 模型，compat 字段支持 Responses 专属的标志。

```typescript
interface OpenAICompletionsCompat {
  supportsStore?: boolean;           // provider 是否支持 `store` 字段（默认：true）
  supportsDeveloperRole?: boolean;   // provider 是否支持 `developer` 角色，否则用 `system`（默认：true）
  supportsReasoningEffort?: boolean; // provider 是否支持 `reasoning_effort`（默认：true）
  supportsUsageInStreaming?: boolean; // provider 是否支持 `stream_options: { include_usage: true }`（默认：true）
  supportsStrictMode?: boolean;      // provider 是否支持工具定义里的 `strict`（默认：false；对有此能力的内置模型在元数据里开启）
  supportsOpenAIGrammarTools?: boolean; // 是否发出 OpenAI 自定义的 Lark/正则语法工具；false 时退回普通函数工具（默认：false；生成的模型目录对有此能力的模型开启）
  supportsMidConvoSystemMessages?: boolean; // 模型是否接受对话开始之后的 system 消息；false 时把它们折叠进开头的提示词（默认：false；生成的模型目录对验证过的模型开启）
  supportsMidConvoToolAdditions?: boolean; // system 消息能否通过 Kimi 风格的 `tools` system 消息在对话中途添加工具；需要 supportsMidConvoSystemMessages（默认：false）
  sendSessionAffinityHeaders?: boolean; // 根据 `sessionId` 发送会话亲和数据（默认：OpenRouter 为 true，其他为 false）
  sessionAffinityFormat?: 'openai' | 'openai-nosession' | 'openrouter'; // 会话亲和的格式：'openai' 使用 `prompt_cache_key`、`session_id`、`x-client-request-id` 和 `x-session-affinity`；'openai-nosession' 使用 `prompt_cache_key`、`x-client-request-id` 和 `x-session-affinity`；'openrouter' 使用 `x-session-id`（默认：自动检测）
  maxTokensField?: 'max_completion_tokens' | 'max_tokens';  // 使用哪个字段名（默认：max_completion_tokens）
  requiresToolResultName?: boolean;  // 工具结果是否必须带 `name` 字段（默认：false）
  requiresAssistantAfterToolResult?: boolean; // 工具结果后面是否必须跟一条 assistant 消息（默认：false）
  requiresNonNullAssistantContent?: boolean; // 回放没有文本的 assistant 消息时，content 是否必须发 "" 而不是 null（默认：false）
  requiresThinkingAsText?: boolean;  // thinking 块是否必须转换成文本（默认：false）
  requiresReasoningContentOnAssistantMessages?: boolean; // 开启推理时，是否所有回放的 assistant 消息都必须带上空的 reasoning_content（默认：对 DeepSeek 自动检测）
  thinkingFormat?: 'openai' | 'openrouter' | 'deepseek' | 'together' | 'baseten' | 'zai' | 'qwen' | 'chat-template' | 'qwen-chat-template' | 'string-thinking' | 'ant-ling'; // 推理参数的格式：'openai' 用 reasoning_effort；'openrouter' 用 reasoning: { effort }；'deepseek' 用 thinking: { type }，支持时再加 reasoning_effort；'together' 用 reasoning: { enabled }，支持时再加 reasoning_effort；'baseten' 用可配置的 chat_template_args，支持时再加 reasoning_effort；'zai' 用 thinking: { type }；'qwen' 用 enable_thinking；'chat-template' 用可配置的 chat_template_kwargs；'qwen-chat-template' 用 chat_template_kwargs.enable_thinking 和 preserve_thinking；'string-thinking' 用顶层的 thinking；'ant-ling' 只对有映射的 effort 使用 reasoning: { effort }（默认：openai）
  chatTemplateKwargs?: Record<string, string | number | boolean | null | { '$var': 'thinking.enabled' | 'thinking.effort' | 'thinking.budget'; omitWhenOff?: boolean }>; // chat_template_kwargs 的值；用 $var 引用由 pi 控制的思考参数
  chatTemplateArgs?: Record<string, string | number | boolean | null | { '$var': 'thinking.enabled' | 'thinking.effort' | 'thinking.budget'; omitWhenOff?: boolean }>; // thinkingFormat 为 'baseten' 时 chat_template_args 的值；用 $var 引用由 pi 控制的思考参数
  thinkingTokenBudgetField?: 'thinking_token_budget' | 'thinking_budget' | 'thinking_budget_tokens'; // 用 thinkingBudgets 限制推理 token 的顶层字段（vLLM / Qwen / llama.cpp）。默认关闭。
  supportsThinkingTokenBudget?: boolean; // 等同于 thinkingTokenBudgetField: 'thinking_token_budget'（vLLM）。建议用 thinkingTokenBudgetField。默认：false。
  cacheControlFormat?: 'anthropic';  // 在 system prompt、最后一个工具、最后一段 user/assistant 文本内容上加 Anthropic 风格的 cache_control
  openRouterRouting?: OpenRouterRouting; // OpenRouter 的路由偏好（默认：{}）
  vercelGatewayRouting?: VercelGatewayRouting; // Vercel AI Gateway 的路由偏好（默认：{}）
}

interface OpenAIResponsesCompat {
  supportsDeveloperRole?: boolean;   // provider 是否支持 `developer` 角色，否则用 `system`（默认：true）
  sessionAffinityFormat?: 'openai' | 'openai-nosession' | 'openrouter'; // 会话亲和头的格式：'openai' 发送 `session_id` 和 `x-client-request-id`；'openai-nosession' 发送 `x-client-request-id`；'openrouter' 发送 `x-session-id`。不影响请求体里的 `prompt_cache_key` 参数（默认：自动检测）
  supportsLongCacheRetention?: boolean; // provider 是否支持 `prompt_cache_retention: "24h"`（默认：true）
  supportsStrictMode?: boolean;      // provider 是否支持严格 JSON Schema 的函数工具（默认：false；对内置的 OpenAI 模型在元数据里开启）
  supportsOpenAIGrammarTools?: boolean; // 是否发出 OpenAI 自定义的 Lark/正则语法工具；false 时退回普通函数工具（默认：false；生成的模型目录对有此能力的模型开启）
}
```

开启提示词缓存时，OpenRouter 请求会根据 `sessionId` 发送 `x-session-id`。Chat Completions 和 Anthropic Messages 都会自动检测 OpenRouter 端点，除非显式设置 `sendSessionAffinityHeaders` 为 false。在兼容 Anthropic 的模型上，`sessionAffinityFormat: "openrouter"` 会选用 `x-session-id`；不设置时使用原有的 `x-session-affinity` 格式。显式的请求头优先于自动生成的头。

如果没有设置 `compat`，库会退回基于 URL 的检测。如果只设置了 `compat` 的一部分，没有指定的字段使用检测出的默认值。这在以下情况下很有用：

- **LiteLLM 代理**：可能不支持 `store` 字段
- **自定义推理服务器**：可能使用非标准的字段名
- **自托管的端点**：支持的功能可能不同

## 用于测试的 Faux Provider

`fauxProvider()` 构建一个在内存中运行、按脚本回复的 provider，用于测试和演示：

```typescript
import {
  createModels,
  fauxAssistantMessage,
  fauxProvider,
  fauxText,
  fauxThinking,
  fauxToolCall,
} from '@earendil-works/pi-ai';

const faux = fauxProvider({
  tokensPerSecond: 50 // 可选
});

const models = createModels();
models.setProvider(faux.provider);

const model = faux.getModel();
const context = {
  messages: [{ role: 'user', content: 'Summarize package.json and then call echo', timestamp: Date.now() }]
};

faux.setResponses([
  fauxAssistantMessage([
    fauxThinking('Need to inspect package metadata first.'),
    fauxToolCall('echo', { text: 'package.json' })
  ], { stopReason: 'toolUse' })
]);

const first = await models.complete(model, context, {
  sessionId: 'session-1',
  cacheRetention: 'short'
});
context.messages.push(first);

context.messages.push({
  role: 'toolResult',
  toolCallId: first.content.find((block) => block.type === 'toolCall')!.id,
  toolName: 'echo',
  content: [{ type: 'text', text: 'package.json contents here' }],
  isError: false,
  timestamp: Date.now()
});

faux.setResponses([
  fauxAssistantMessage([
    fauxThinking('Now I can summarize the tool output.'),
    fauxText('Here is the summary.')
  ])
]);

const s = models.stream(model, context);
for await (const event of s) {
  console.log(event.type);
}

// 可选：多个 faux 模型，用于测试切换模型
const multiModel = fauxProvider({
  provider: 'faux-multi',
  models: [
    { id: 'faux-fast', reasoning: false },
    { id: 'faux-thinker', reasoning: true }
  ]
});
models.setProvider(multiModel.provider);
const thinker = multiModel.getModel('faux-thinker');

console.log(thinker?.reasoning);
console.log(faux.getPendingResponseCount());
console.log(faux.state.callCount);
```

说明：
- 回复按请求开始的顺序从队列里取出。
- 如果队列为空，faux provider 会返回一条 assistant 错误消息，`errorMessage: "No more faux responses queued"`。
- 用 `faux.setResponses([...])` 替换剩余的队列，用 `faux.appendResponses([...])` 追加更多回复。
- `faux.models` 提供所有 faux 模型。`faux.getModel()` 返回第一个，`faux.getModel(id)` 返回指定的那个。
- 用 `fauxAssistantMessage(...)` 编写脚本化的 assistant 回复。用 `fauxText(...)`、`fauxThinking(...)` 和 `fauxToolCall(...)` 构建内容块，不用手动填写底层字段。
- 用量按大约每 4 个字符 1 个 token 估算。当有 `sessionId` 且 `cacheRetention` 不是 `"none"` 时，会自动模拟提示词缓存的读写。
- 工具调用的参数通过 `toolcall_delta` 片段逐步流式输出。
- 默认情况下，每个流式片段在各自的微任务里发出。设置 `tokensPerSecond` 可以按真实时间控制片段的发送节奏。
- 预期的用法是每个句柄对应一条确定的脚本化流程。如果需要相互独立的并发流程，请用不同的 `provider` id 创建多个 faux provider。

## 跨 Provider 交接

这个库支持在同一个对话里在不同的 LLM provider 之间无缝交接。这让你可以在对话中途切换模型，同时保留上下文，包括文本、工具调用和工具结果。

当来自一个 provider 的消息被发给另一个 provider 时，库会自动转换它们以保证兼容：

- **user 消息和工具结果消息** 原样传递
- **来自同一个 provider、API 和模型的 assistant 消息** 原样保留，包括 thinking 块
- **来自不同模型的 assistant 消息** 会丢掉其中的 thinking 块。签名和加密的推理内容只对生成它们的那个模型有效，而以纯文本形式发送的可读 thinking 会让新模型把它当成回复的一部分
- **工具调用和普通文本** 原样保留

```typescript
import { createModels, type Context } from '@earendil-works/pi-ai';
import { anthropicProvider } from '@earendil-works/pi-ai/providers/anthropic';
import { openaiProvider } from '@earendil-works/pi-ai/providers/openai';
import { googleProvider } from '@earendil-works/pi-ai/providers/google';

const models = createModels();
models.setProvider(anthropicProvider());
models.setProvider(openaiProvider());
models.setProvider(googleProvider());

const context: Context = { messages: [] };

// 从 Claude 开始
const claude = models.getModel('anthropic', 'claude-sonnet-4-5')!;
context.messages.push({ role: 'user', content: 'What is 25 * 18?', timestamp: Date.now() });
context.messages.push(await models.completeSimple(claude, context, { reasoning: 'medium' }));

// 切换到 GPT-5——它能看到 Claude 的答案，但看不到 Claude 的 thinking
const gpt5 = models.getModel('openai', 'gpt-5-mini')!;
context.messages.push({ role: 'user', content: 'Is that calculation correct?', timestamp: Date.now() });
context.messages.push(await models.complete(gpt5, context));

// 切换到 Gemini
const gemini = models.getModel('google', 'gemini-2.5-flash')!;
context.messages.push({ role: 'user', content: 'What was the original question?', timestamp: Date.now() });
const geminiResponse = await models.complete(gemini, context);
```

所有 provider 都能处理来自其他 provider 的消息——文本、工具调用和结果（包括图片）、thinking 块（换模型时丢弃），以及带有部分内容的被中断消息。这让工作流变得很灵活：先用一个快速的模型开始，遇到复杂推理时换成能力更强的模型，或者在某个 provider 故障时保持对话不中断。

## System 消息

`Context.systemPrompt` 和 `Context.tools` 是开头那条 system 消息的简写。公开的入口（`Models.stream()`、`streamSimple()`、`complete()`、`completeSimple()`）接受 `Context`，并调用一次 `normalizeContext()`；它们下面的所有部分，包括 `Provider.stream()`、`ProviderStreams` 和 API 实现模块，收到的都是得到的 `TranscriptContext`，它只有 `messages`。对话记录还可以在对话后面携带 system 消息，用来修改提示词或工具集，而不必改写历史：

```typescript
interface SystemMessage {
  role: "system";
  content: string | TextContent[];             // 开头的那条：基础提示词；后面的：追加的指令
  sections?: Record<string, string | null>;    // 具名的提示词段落；后面的消息按名字打补丁，null 表示删除
  toolsAdded?: Tool[];                         // 从这里开始可用的工具
  toolsRemoved?: ToolReference[];              // 从这里开始不再可用的工具
  timestamp: number;
}
```

段落是不透明的文本，原样渲染在 `content` 之后，用空行分隔。让每个段落自带边界（一个标签、一个标题），这样模型能把更新和原来的内容对应起来。按顺序回放所有 system 消息，就得到当前的提示词和工具；回放辅助函数接受消息列表：

```typescript
import { getCurrentSystemPrompt, getCurrentTools } from "@earendil-works/pi-ai";

const messages: Message[] = [
  { role: "system", content: "You are helpful.", sections: { rules: "<rules>Be brief.</rules>" }, toolsAdded: [readTool], timestamp: 1 },
  { role: "user", content: "hi", timestamp: 2 },
  { role: "system", content: "", sections: { rules: "<rules>Be thorough.</rules>" }, toolsRemoved: [{ name: "read" }], timestamp: 3 },
];
getCurrentSystemPrompt(messages); // "You are helpful.\n\n<rules>Be thorough.</rules>"
getCurrentTools(messages);        // []
```

自定义的 `Provider` 或 `ProviderStreams` 实现也用同样的方式从 `context.messages` 读取提示词和工具；在这一层，`context.systemPrompt` 和 `context.tools` 不存在。

接受对话中途 system 消息的模型（模型 compat 设置里的 `supportsMidConvoSystemMessages`，由生成的模型目录对验证过的模型设置），会在原位置收到每条后来的 system 消息，这样缓存的前缀保持不变；段落的变化会按名字标注给模型。其他所有模型收到的是 `collapseSystemMessages(transcript)`：回放得到的提示词和当前工具作为开头的 system 消息，后来的 system 消息被丢掉。

同时设置了 `supportsMidConvoToolChanges` 的 Anthropic 模型会以原生块的形式发送工具变化（`inline-tools-2026-09-15` beta）：顶层的工具列表包含初始工具加上一个稳定的延迟占位符，并且永远不变；后来的工具在 `tool_addition` 块里按值定义（同名的新定义会替换旧定义）；移除则是 `tool_removal` 引用。这样工具变化不会让提示词缓存失效。这要求至少有一个初始工具；否则只把当前工具列表和 system 文本一起放在顶层发送。

带 `supportsAdditionalTools` 的 OpenAI Responses 模型像 Codex 一样，在 `additional_tools` 项里声明每个工具：初始工具放在输入开头的一项里，后来的添加和重新定义放在各自消息的位置，没有顶层工具列表。后面的项会替换前面项里的同名定义，但不能替换顶层工具，也不能移除任何工具，所以移除会以文本形式宣布，后续更新会重申哪些工具仍然不可用，对已移除工具的调用会在执行时失败。只带 `supportsToolSearch` 的 OpenAI Responses 模型，以及带 `supportsMidConvoToolAdditions` 的 Kimi 模型，把新工具锚定在各自的消息位置；遇到移除或重新声明的名字时，会把截至那时的工具状态一次性移到顶层列表里。其他情况一律把当前工具列表放在顶层发送。

## 上下文序列化

`Context` 对象可以用标准的 JSON 方法轻松地序列化和反序列化，所以持久化对话、实现聊天历史、在服务之间传递上下文都很简单：

```typescript
const context: Context = {
  systemPrompt: 'You are a helpful assistant.',
  messages: [
    { role: 'user', content: 'What is TypeScript?', timestamp: Date.now() }
  ]
};

const model = models.getModel('openai', 'gpt-4o-mini')!;
const response = await models.complete(model, context);
context.messages.push(response);

// 序列化整个上下文
const serialized = JSON.stringify(context);

// 保存到数据库、localStorage、文件等
localStorage.setItem('conversation', serialized);

// 之后：反序列化并继续对话
const restored: Context = JSON.parse(localStorage.getItem('conversation')!);
restored.messages.push({ role: 'user', content: 'Tell me more about its type system', timestamp: Date.now() });

// 用任意模型继续
const newModel = models.getModel('anthropic', 'claude-3-5-haiku-20241022')!;
const continuation = await models.complete(newModel, restored);
```

模型也是普通的、可序列化的数据——不附带任何函数或实现——所以要持久化"这个对话用的是哪个模型"，一个 `JSON.stringify` 就够了。

> **注意**：如果上下文里有图片（像"图像输入"一节那样以 base64 编码），它们也会被序列化。

## 在浏览器中使用

这个库支持浏览器环境。核心入口和 provider 工厂都没有副作用，可以干净地打包。浏览器里没有环境变量，所以要显式传入 API key——或者注入一个 `CredentialStore`（例如基于 localStorage 的），让 provider 的鉴权从已存储的凭据里解析：

```typescript
import { createModels } from '@earendil-works/pi-ai';
import { anthropicProvider } from '@earendil-works/pi-ai/providers/anthropic';

const models = createModels();
models.setProvider(anthropicProvider());

const model = models.getModel('anthropic', 'claude-3-5-haiku-20241022')!;
const response = await models.complete(model, {
  messages: [{ role: 'user', content: 'Hello!', timestamp: Date.now() }]
}, {
  apiKey: 'your-api-key'
});
```

> **安全警告**：在前端代码里暴露 API key 是危险的。任何人都能提取并滥用你的 key。只在内部工具或演示里这样做。生产环境的应用请使用后端代理，把 API key 安全地保管在服务端。

浏览器兼容性说明：

- 浏览器环境不支持 Amazon Bedrock（`bedrock-converse-stream`）。它仍然可能出现在模型列表里，但调用会在运行时失败。
- OAuth 登录流程只能在 Node 中运行。它们藏在打包工具看不透的导入后面惰性加载，所以注册一个支持 OAuth 的 provider 不会把只能在 Node 中运行的代码打进浏览器包——只有真正去登录时才会加载。
- 如果 Web 应用需要 Bedrock 或基于 OAuth 的鉴权，请使用服务端代理或后端服务。

## 打包与 Tree Shaking

想要小的打包体积、以及低开销的不打包脚本，就只导入模型运行时和你需要的 provider：

```typescript
import { createModels } from '@earendil-works/pi-ai/models';
import { openaiProvider } from '@earendil-works/pi-ai/providers/openai';

const models = createModels();
models.setProvider(openaiProvider());
```

规则：

- `@earendil-works/pi-ai/models` 导出模型运行时（`createModels`、`createProvider`、模型辅助函数及它们的类型），不包含 schema 校验、内置模型目录和 SDK 实现。其他类型仍然可以从根模块 `import type`。
- `@earendil-works/pi-ai` 是核心入口，不导入内置模型目录、真正的 provider 工厂或 SDK 实现，但会立即导入 schema 校验（pi-schema）。不打包的 Node 脚本不会摇掉它没用到的导出；如果你只需要 `./models`、`./providers/faux` 和特定的 `./utils/*` 子路径，优先导入它们。
- `@earendil-works/pi-ai/providers/<provider>` 只导入该 provider 的模型目录和惰性 API 包装层。
- `@earendil-works/pi-ai/providers/all` 导入每个内置 provider 工厂和所有模型目录。只在你想要完整的内置集合时使用它。
- 有代码分割时，provider 的 SDK 留在惰性代码块里，第一次请求时才加载。
- 没有代码分割时，打包工具会把可达的惰性 API 实现合并进单一的包里。这样单个 provider 的包会包含该 provider 的 SDK；`providers/all` 会包含所有静态可见的 SDK。Bedrock 是例外：它的 AWS SDK 实现通过一个打包工具看不透的、只能在 Node 中运行的导入来加载。
- 直接导入 `@earendil-works/pi-ai/api/<api-id>` 会立即加载该 API 实现及其 SDK。

新的打包应用请避免使用 `@earendil-works/pi-ai/compat`；它保留了旧的全局 API，并导入全部内置模型目录。

对于单文件的 Node ESM 包，有些 SDK 依赖可能仍然在内部使用动态的 CommonJS `require()`。如果你看到 `Dynamic require of "child_process" is not supported` 这样的错误，给包加一个 Node `require` 垫片。用 esbuild 时：

```bash
esbuild app.js --bundle --platform=node --format=esm \
  --banner:js='import { createRequire } from "module";const require = createRequire(import.meta.url);' \
  --outfile=app.bundle.js
```

这只适用于 Node 包；它不是浏览器或 Cloudflare Workers 的解决办法。

Bedrock 只能在 Node 中运行。像其他 provider 一样添加它即可：

```typescript
import { createModels } from '@earendil-works/pi-ai';
import { amazonBedrockProvider } from '@earendil-works/pi-ai/providers/amazon-bedrock';

const models = createModels();
models.setProvider(amazonBedrockProvider());
```

在常规的 Node 包使用方式和代码分割的包里，Bedrock 会惰性加载它的 AWS SDK 实现。如果是一个必须包含 Bedrock 支持的独立单文件包，请显式注册实现模块：

```typescript
import { setBedrockProviderModule } from '@earendil-works/pi-ai/api/bedrock-converse-stream.lazy';
import { bedrockProviderModule } from '@earendil-works/pi-ai/bedrock-provider';

setBedrockProviderModule(bedrockProviderModule);
```

这个显式覆盖会把 AWS SDK 打进包里。没有它的话，Bedrock 那个看不透的运行时导入会要求在运行时能找到包里的 Bedrock 实现文件。

在动态导入处分割的 Node 包（esbuild 的 `splitting: true`）可以把 Bedrock 和 OAuth 登录流程留在包里，但保持惰性：用字面量形式的动态导入注册加载器，打包工具会把它们变成首次使用时才加载的代码块：

```typescript
import { registerLazyBedrockProvider } from '@earendil-works/pi-ai/lazy-bedrock-provider';
import { registerLazyOAuthFlows } from '@earendil-works/pi-ai/lazy-oauth';

registerLazyBedrockProvider();
registerLazyOAuthFlows();
```

这两个模块都只能在 Node 中运行；永远不要把它们导入浏览器包。

### 按请求覆盖 Provider 的环境变量

在流式选项里传入 `env`，可以把 provider 配置限定在单个请求里。provider 鉴权和配置（比如 Cloudflare 账号 ID、Azure OpenAI 设置、Vertex 的项目和区域、Bedrock 设置、`PI_CACHE_RETENTION`，以及 `HTTP_PROXY`/`HTTPS_PROXY`）会优先使用 `env` 里的值，然后才是进程的环境变量。

```typescript
const models = builtinModels();
const model = models.getModel('cloudflare-ai-gateway', 'workers-ai/@cf/moonshotai/kimi-k2.6')!;

const response = await models.complete(model, context, {
  env: {
    CLOUDFLARE_API_KEY: '...',
    CLOUDFLARE_ACCOUNT_ID: 'account-id',
    CLOUDFLARE_GATEWAY_ID: 'gateway-id'
  }
});
```

当一个进程的不同请求需要不同的 provider 设置，或者不希望环境变量泄漏到某次 provider 调用里时，就用这个办法。

## OAuth Provider

有几个 provider 支持用 OAuth 鉴权，代替静态的 API key：

- **Anthropic**（Claude Pro/Max 订阅）
- **OpenAI**（用 ChatGPT 登录：通过 OpenAI API 使用 ChatGPT 订阅）
- **OpenAI Codex**（ChatGPT Plus/Pro 订阅，可以使用 GPT-5.x Codex 模型）
- **GitHub Copilot**（Copilot 订阅）
- **OpenRouter**（OAuth PKCE，生成一个由用户控制的 API key）

这些 provider 都在 `provider.auth.oauth` 上带有一个 `OAuthAuth`，它有三个操作：`login(interaction)` 使用与 provider 无关的 `AuthInteraction.prompt()`/`notify()` 协议，返回一份凭据；`refresh(credential, signal)` 在适用时刷新快要过期的凭据；`toAuth(credential)` 推导出请求用的鉴权（GitHub Copilot 每个账号不同的 base URL 就来自这里）。provider 的登录交互和刷新调用总会带一个具体的 abort 信号。刷新是自动的：`models.getAuth(providerId)` 和请求路径会在凭据存储的锁里刷新过期的 token，所以并发的请求和进程不会重复刷新。OpenRouter 的 OAuth 流程返回的是一个永久的 API key，所以它的刷新操作什么都不做。

```typescript
import { createModels } from '@earendil-works/pi-ai';
import { anthropicProvider } from '@earendil-works/pi-ai/providers/anthropic';

const models = createModels({ credentials: myStore }); // 持久化的 CredentialStore
models.setProvider(anthropicProvider());

// 登录：由 Models 驱动流程，并持久化凭据
await models.login('anthropic', 'oauth', {
  prompt: async (p) => {
    // p.type: 'text' | 'secret' | 'select' | 'manual_code'
    // manual_code 提示会和本地回调服务器竞争；服务器先完成时，p.signal 会中断这些提示
    return await askUser(p.message);
  },
  notify: (event) => {
    // event.type: 'info' | 'auth_url' | 'device_code' | 'progress'
    if (event.type === 'info') {
      console.log(event.message);
      for (const link of event.links ?? []) console.log(`${link.label ?? 'More information'}: ${link.url}`);
    }
    if (event.type === 'auth_url') console.log(`Open: ${event.url}`);
    if (event.type === 'device_code') console.log(`Code: ${event.userCode} at ${event.verificationUri}`);
    if (event.type === 'progress') console.log(event.message);
  },
});

// 从这里开始，请求会自动解析并刷新 token
const model = models.getModel('anthropic', 'claude-sonnet-4-5')!;
await models.complete(model, context);

// 登出
await models.logout('anthropic');
```

### Vertex AI

Vertex AI 模型支持 Google Cloud API key 或应用默认凭据（ADC）两种方式。它自己的 API key 登录流程可以配置其中任意一种：

- **API key**：设置 `GOOGLE_CLOUD_API_KEY`，或者在调用选项里传入 `apiKey`。
- **本地开发（ADC）**：运行 `gcloud auth application-default login`
- **CI/生产环境（ADC）**：设置 `GOOGLE_APPLICATION_CREDENTIALS`，指向一个服务账号的 JSON 密钥文件

使用 ADC 时，还要设置 `GOOGLE_CLOUD_PROJECT`（或 `GCLOUD_PROJECT`）和 `GOOGLE_CLOUD_LOCATION`。也可以在调用选项里传入 `project`/`location`。使用 `GOOGLE_CLOUD_API_KEY` 时，不需要 `project` 和 `location`。

```bash
# 本地（使用你的用户凭据）
gcloud auth application-default login
export GOOGLE_CLOUD_PROJECT="my-project"
export GOOGLE_CLOUD_LOCATION="us-central1"

# CI/生产环境（服务账号密钥文件）
export GOOGLE_APPLICATION_CREDENTIALS="/path/to/service-account.json"
```

官方文档：[Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials)

### 命令行登录

最快的鉴权方式：

```bash
npx @earendil-works/pi-ai login              # 交互式选择 provider
npx @earendil-works/pi-ai login anthropic    # 登录指定的 provider
npx @earendil-works/pi-ai list               # 列出可用的 provider
```

凭据保存在当前目录的 `auth.json` 里。

### 以编程方式使用 OAuth

内置的登录和刷新流程是 provider 的私有实现。请使用 provider 自己的 `OAuthAuth`，它可以和 `CredentialStore` 组合，并通过 `Models` 获得带锁的自动刷新。`@earendil-works/pi-ai/oauth` 入口只保留了 coding-agent 扩展的 OAuth 兼容性所需的类型声明。

各 provider 的说明：

**OpenAI Codex**：已被 OpenAI provider 上的"用 ChatGPT 登录"取代。需要 ChatGPT Plus 或 Pro 订阅。可以使用 GPT-5.x Codex 模型，它们有更大的上下文窗口和推理能力。在流式选项里提供了 `sessionId` 时，除非 `cacheRetention` 是 `"none"`，库会自动处理基于会话的提示词缓存。可以在流式选项里把 `transport` 设为 `"sse"`、`"websocket"` 或 `"auto"`，来选择 Codex Responses 的传输方式。在带 `sessionId` 并开启了缓存保留的情况下使用 WebSocket 时，连接会按会话复用，闲置 5 分钟后过期。用完后调用 `cleanupSessionResources(sessionId)`，以免连接池里的连接让进程一直不退出。

**Azure OpenAI (Responses)**：只使用 Responses API。设置 `AZURE_OPENAI_API_KEY`，再设置 `AZURE_OPENAI_BASE_URL` 或 `AZURE_OPENAI_RESOURCE_NAME` 之一。`AZURE_OPENAI_BASE_URL` 同时支持 `https://<resource>.openai.azure.com` 和 `https://<resource>.cognitiveservices.azure.com`；根端点会自动规范化为 `.../openai/v1`。需要时用 `AZURE_OPENAI_API_VERSION`（默认 `v1`）覆盖 API 版本。部署名默认被当作模型 ID；可以用 `azureDeploymentName` 覆盖，或者用 `AZURE_OPENAI_DEPLOYMENT_NAME_MAP` 传入逗号分隔的 `model-id=deployment` 对（例如 `gpt-4o-mini=my-deployment,gpt-4o=prod`）。旧式的基于部署的 URL 刻意不支持。

**GitHub Copilot**：如果遇到 "The requested model is not supported" 错误，请在 VS Code 里手动启用这个模型：打开 Copilot Chat，点击模型选择器，选中该模型（带警告图标的），然后点击 "Enable"。

## 从旧的全局 API 迁移

旧版本暴露的是一套全局 API：`stream()`/`complete()` 通过全局注册表按 `model.api` 分发、同步读取模型目录的 `getModel()`/`getModels()`/`getProviders()`、`registerApiProvider()`、`getEnvApiKey()`，以及每个 API 各自的惰性流式函数。这套接口原封不动地保留在 **compat 入口**上：

```typescript
// 之前
import { getModel, complete } from '@earendil-works/pi-ai';

// 之后（行为完全一致，只改一处导入路径）
import { getModel, complete } from '@earendil-works/pi-ai/compat';
```

compat 是根入口的严格超集，所以一个文件可以整体切换导入路径。它会在未来的版本里移除；请迁移到 `createModels()` + provider 工厂：

| 旧 | 新 |
|-----|-----|
| `getModel('openai', 'gpt-4o-mini')` | `models.getModel('openai', 'gpt-4o-mini')`，或 `providers/all` 里的 `getBuiltinModel()` |
| `getModels('anthropic')` / `getProviders()` | `models.getModels('anthropic')` / `models.getProviders()`，或 `getBuiltin*` |
| `stream(model, ctx, opts)`（注入环境变量里的 key） | `models.stream(model, ctx, opts)`（由 provider 解析鉴权） |
| `registerApiProvider({ api, stream, streamSimple })` | `createProvider({ id, auth, models, api })` + `models.setProvider()` |
| `getEnvApiKey('openai')` | `await models.getAuth(model.provider)` |
| `streamAnthropic(model, ctx, opts)` | `@earendil-works/pi-ai/api/anthropic-messages` 里的 `stream`，或者集合里的某个 provider |
| `registerFauxProvider()` | `fauxProvider()` + `models.setProvider()` |
| `getImageModel('openrouter', id)` / `generateImages(model, ctx, { apiKey })` | `models.getModelOfType('image', 'openrouter', id)` / `models.generateImages(model, ctx)` |

曾短暂存在过的独立 `ImagesModels`/`ImagesProvider` 集合（`createImagesModels()`、`createImagesProvider()`、`openrouterImagesProvider()`、`builtinImagesModels()`）已经没有了：图像模型现在就在普通的 provider 上。把 `builtinImagesModels()` 换成 `builtinModels()`，`imagesModels.getModel()` 换成 `models.getModelOfType('image', ...)`，`createImagesProvider({ models, api })` 换成 `createProvider({ models, images })`。旧的复数形式图像类型名已经移除；请使用 `ImageModel` 和 `ImageApi`，并在图像模型的字面量里加上 `type: "image"`。

## 开发

### 添加新的 Provider

添加一个新的 LLM provider 需要改动多个文件。分层结构是：API 实现在 `src/api/`，provider 工厂在 `src/providers/`，稳定的、生成的模型目录包装在 `src/providers/<id>.models.ts`，由 `src/models.generated.ts` 注册它们。这份清单涵盖了所有必要的步骤：

#### 1. 核心类型（`src/types.ts`）

- 如果是新的 API，把 API 标识加入 `KnownApi`（例如 `"bedrock-converse-stream"`）
- 把 provider 名加入 `KnownProvider`（例如 `"amazon-bedrock"`）
- 把选项类型加入 `ApiOptionsMap`

#### 2. API 实现（`src/api/<api-id>.ts`，仅限新 API）

新建一个 API 实现文件（例如 `bedrock-converse-stream.ts`），只导出 `stream` 和 `streamSimple`，并包含：

- 一个继承 `StreamOptions` 的选项接口（例如 `BedrockOptions`）
- 消息转换函数，把 `TranscriptContext` 里的消息转换成 provider 的格式；用 `getInitialSystemMessage()`、`getCurrentTools()` 和 `resolveTranscript()` 从对话记录里读取提示词和工具
- 如果 provider 支持工具，还要有工具转换
- 回复解析，发出标准化的事件（`text`、`tool_call`、`thinking`、`usage`、`stop`）

添加一个惰性包装 `src/api/<api-id>.lazy.ts`（通过 `lazyApi()` 实现 `<name>Api()`），让 provider 可以引用这个实现而不导入它的 SDK。在 `src/index.ts` 里添加需要继续从 `@earendil-works/pi-ai` 导出的根级 `export type` 重新导出。

#### 3. 模型目录（`catalog/providers/<id>.ts`）

- 添加一个 provider 定义，并在 `catalog/providers/index.ts` 里注册它；构建顺序和辅助函数见 `catalog/README.md`
- 把支持聊天/工具的 provider 数据映射为 `Model`，图像生成数据映射为 `ImageModel`，models.dev 上 `type: "decision"` 的条目映射为 `ClassifierModel`；数据填充时会把被忽略提交的 `src/providers/data/<id>.json` 里的值按 API 分组，而稳定的 `src/providers/<id>.models.ts` 包装会直接从这些 JSON 键推导出精确的模型/API 类型
- 让模型 id 在每个 provider 的每种模型类型内保持唯一；当一个上游模型支持多种操作时，生成多个独立的条目
- 在 provider 定义里处理 provider 特有的怪癖（定价格式、能力标志、模型 ID 变换）

#### 4. Provider 工厂（`src/providers/<id>.ts`）

- 用 `createProvider()` 把模型目录、鉴权和惰性 API 包装连接起来
- 鉴权：标准的 key 类 provider 用 `envApiKeyAuth`；环境来源的鉴权（AWS profile、ADC）用自定义的 `ApiKeyAuth`；有 OAuth 流程的用 `lazyOAuth`
- 在 `src/providers/all.ts` 里注册工厂
- 如果是新的 API：在 `src/compat.ts` 的内置列表里注册它；`package.json` 里的 `./api/*` 子路径导出已经覆盖了新模块

#### 5. 测试（`test/`）

新建或更新测试文件，覆盖新的 provider：

- `stream.test.ts` - 基本的流式输出和工具使用
- `tokens.test.ts` - token 用量报告
- `abort.test.ts` - 请求取消
- `empty.test.ts` - 空消息处理
- `context-overflow.test.ts` - 上下文超限错误
- `unicode-surrogate.test.ts` - Unicode 处理
- `tool-call-without-result.test.ts` - 孤儿工具调用
- `image-tool-result.test.ts` - 工具结果里的图片
- `total-tokens.test.ts` - token 计数的准确性
- `cross-provider-handoff.test.ts` - 跨 provider 回放上下文
- `providers.test.ts` - 列出 provider 和解析鉴权

对于 `cross-provider-handoff.test.ts`，至少添加一组 provider/模型。如果 provider 提供多个模型家族（例如 GPT 和 Claude），每个家族至少添加一组。

对于鉴权方式不标准的 provider（AWS、Google Vertex），新建一个类似 `bedrock-utils.ts` 的工具文件，放检测凭据的辅助函数。

#### 6. 集成到 Coding Agent（`../coding-agent/`）

更新 `src/core/model-resolver.ts`：

- 在 `defaultModelPerProvider` 里为该 provider 添加默认模型 ID

更新 `src/cli/args.ts`：

- 在帮助文本里添加环境变量的说明

更新 `docs/providers.md`：

- 添加配置说明、环境变量和 `auth.json` 的键

#### 7. 文档

更新 `packages/ai/README.md`：

- 加入"支持的 Provider"列表
- 说明 provider 特有的选项或鉴权要求
- 把环境变量加入"环境变量"一节

#### 8. 变更日志

在 `packages/ai/CHANGELOG.md` 的 `## [Unreleased]` 下添加一条：

```markdown
### Added
- Added support for [Provider Name] provider ([#PR](link) by [@author](link))
```

## 许可证

MIT
