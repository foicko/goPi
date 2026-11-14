# 第 5 课：四个工具——read / write / edit / bash，以及 truncate

[目录](../pi-source-tour.md) · [上一课](./lesson4-errors-and-abort.md) · [下一课](./lesson6-agent-class.md)

> 2026-11-13 · 来源：用户说"开始第 5 课"

**读**（都在 `study/04-tools/`）：
- `truncate.ts`：`truncateHead`、`truncateTail`、`truncateStringToBytesFromEnd`。
- `read.ts`：`createReadToolDefinition` 的 `execute`，文本分支，以及 `selectLinesFromBuffer`。
- `write.ts`：`execute`。
- `file-mutation-queue.ts`：`withFileMutationQueue`。
- `edit.ts`：`prepareEditArguments`、`execute`。
- `edit-diff.ts`：`applyEditsToNormalizedContent`、`fuzzyFindText`、`normalizeForFuzzyMatch`、`applyReplacementsToOriginal`、四个 `get…Error`。
- `bash.ts`：`createLocalShellOperations` 的 `exec`、`createShellToolDefinition` 的 `execute`。

**先跳过**：
- 图片处理（`processImage`），以及流式读大文件的 `selectLinesFromStream`。
- `widenReplacementsToLines` 的细节，以及 diff 显示（`formatDisplayDiff`，goPi 的 `tools/diff` 已经实现）。
- `spawnHook` 和 `PI_*` 环境变量、`structuredContent`、powershell.ts、bash-executor.ts（给用户手动执行 `!命令` 用的）。

## 5.1 一个工具由哪几部分组成

四个工具的骨架都一样：

```ts
return {
	name: "read",
	label: "read",                                   // 给界面看
	description: `Read the contents of a file. … output is truncated to ${DEFAULT_MAX_LINES} lines or …KB …
	              Use offset/limit for large files. When you need the full file, continue with offset until complete.`,
	promptSnippet / promptGuidelines,                // 写进 system prompt 的一句简介和准则（"用 read，不要用 cat"）
	parameters: readSchema,                          // JSON Schema：模型看到的参数说明
	prepareArguments?,                               // 校验前的兼容垫片（edit 有）
	async execute(toolCallId, params, signal, onUpdate, ctx) { … return { content, details } },
};
```

- **description 和 schema 的描述是写给模型的说明书。** 比如 read 在描述里就告诉模型"会截断，用 offset 继续"，edit 的参数描述反复强调"唯一""不重叠""相对原文件"。模型会不会正确使用一个工具，很大程度取决于这些文字。
- **operations 接口**（`ReadOperations`、`WriteOperations`、`EditOperations`、`BashOperations`）：所有文件和进程操作都通过一个可替换的对象。把它换成 SSH 版本，工具逻辑一行都不用改。
- **相对路径都按 `cwd` 解析**：`resolveToCwd(path, ctx?.cwd || cwd)`。
- **失败就 `throw`**：第 3 课讲过，循环会把异常变成 `isError` 的结果。例外是 bash 的非 0 退出码：它返回 `isError: true`，不抛异常（5.6）。

## 5.2 truncate：两个限制，两个方向

![truncateHead 和 truncateTail](../images/lesson5-truncate-head-tail.svg)

```ts
export const DEFAULT_MAX_LINES = 2000;
export const DEFAULT_MAX_BYTES = 50 * 1024;

export function truncateHead(content, options = {}) {
	…
	if (totalLines <= maxLines && totalBytes <= maxBytes) return { content, truncated: false, … };

	const firstLineBytes = Buffer.byteLength(lines[0], "utf-8");
	if (firstLineBytes > maxBytes) {
		return { content: "", truncated: true, truncatedBy: "bytes", firstLineExceedsLimit: true, … };
	}

	for (let i = 0; i < lines.length && i < maxLines; i++) {
		const lineBytes = Buffer.byteLength(lines[i], "utf-8") + (i > 0 ? 1 : 0);   // +1：行之间的 \n
		if (outputBytesCount + lineBytes > maxBytes) { truncatedBy = "bytes"; break; }
		outputLinesArr.push(lines[i]);
		outputBytesCount += lineBytes;
	}
	…
}
```

- **两个限制先到先截**：2000 行防止"很多短行"，50KB 防止"少数超长行"（例如压缩过的 JS）。`truncatedBy` 记录是哪一个限制先到，提示文字会不同。
- **只保留完整的行**：截出半行容易让模型误解（例如半个 JSON）。
- **字节按 UTF-8 算**：`Buffer.byteLength` 而不是 `.length`。JS 字符串的 `.length` 是 UTF-16 单元数，一个汉字算 1，实际占 3 个字节。
- **`splitLinesForCounting`**：去掉末尾 `\n` 产生的空行，否则 "a\nb\n" 会被数成 3 行。
- **两种只能截半行的情况**：
  - head 方向：第一行就超过 50KB 时，返回空内容并标记 `firstLineExceedsLimit`，由 read 换一种提示（5.3）。
  - tail 方向：最后一行就超过 50KB 时，保留这一行的末尾（`lastLinePartial`）。`truncateStringToBytesFromEnd` 用 `(buf[start] & 0xc0) === 0x80` 跳过 UTF-8 的续字节，保证从一个完整字符开始。
- **方向的选择**：读文件时，开头最有用，后面可以翻页（head）；命令输出的结尾最有用，错误和最终结果都在最后（tail）。

截断只是一半，另一半是**告诉模型被截断了、剩下的在哪里**。这部分由各个工具自己写（5.3、5.6）。

## 5.3 read：截断后给一句"怎么继续"的提示

```ts
const startLine = offset ? Math.max(0, offset - 1) : 0;       // offset 从 1 开始，和编辑器行号一致
…
if (startLine >= totalFileLines) {
	throw new Error(`Offset ${offset} is beyond end of file (${totalFileLines} lines total)`);
}
if (truncation.firstLineExceedsLimit) {
	outputText = `[Line ${startLineDisplay} is ${firstLineSize}, exceeds 50.0KB limit. Use bash: sed -n '${startLineDisplay}p' ${path} | head -c ${DEFAULT_MAX_BYTES}]`;
} else if (truncation.truncated) {
	outputText = truncation.content + `\n\n[Showing lines ${startLineDisplay}-${endLineDisplay} of ${totalFileLines}. Use offset=${nextOffset} to continue.]`;
} else if (userLimitedLines !== undefined && startLine + userLimitedLines < totalFileLines) {
	outputText = `${truncation.content}\n\n[${remaining} more lines in file. Use offset=${nextOffset} to continue.]`;
} else {
	outputText = truncation.content;
}
```

- **三种提示，都给出下一步的具体参数**：模型不用自己算行号，照着 `offset=N` 再调一次就行。第一行太长时，read 没办法处理，就直接告诉模型改用哪条 bash 命令。
- **模型给的 `limit` 先生效**，然后才是 2000 行或 50KB 的截断。
- **中断处理**：read 在 `execute` 外面包了一个 Promise，注册 `abort` 监听器，一中断就立刻 `reject`，不用等文件读完。在后台继续跑的异步函数用 `if (aborted) return` 收尾。read 只读不写，中途放弃不会留下任何问题，所以可以这样做。
- `details: { truncation }` 给界面显示"已截断"；`content` 给模型。

## 5.4 write 和 withFileMutationQueue

```ts
const absolutePath = resolveToCwd(path, ctx?.cwd || cwd);
return withFileMutationQueue(absolutePath, async () => {
	// Do not reject from an abort event listener here: that would release the
	// mutation queue while an in-flight filesystem operation may still finish.
	const throwIfAborted = () => { if (signal?.aborted) throw new Error("Operation aborted"); };
	throwIfAborted();
	await ops.mkdir(dir);                 // 自动创建父目录
	throwIfAborted();
	await ops.writeFile(absolutePath, content);
	throwIfAborted();
	return { content: [{ type: "text", text: `Successfully wrote to ${path}` }], details: undefined };
});
```

- **为什么写操作不能像 read 那样立刻 reject**：一旦 reject，`withFileMutationQueue` 就会放行下一个操作，而上一个 `writeFile` 可能还在执行。两次写同一个文件就重叠了。所以写操作只在每个 `await` 之后检查 `signal.aborted`，让当前这一步真正完成后才退出。
- 给模型的结果只有一句话。写入的内容模型自己知道，界面直接从参数里拿 `content` 显示。

`withFileMutationQueue` 是第 3 课"并行执行"的配套：同一批里两个 edit 改同一个文件，如果并发执行，两个都读到旧内容，后写的覆盖先写的。

```ts
const registration = registrationQueue.then(async () => {
	const key = await getMutationQueueKey(filePath);              // realpath：不同写法的同一个文件排进同一队列
	const currentQueue = fileMutationQueues.get(key) ?? Promise.resolve();
	let releaseNext!: () => void;
	const nextQueue = new Promise<void>((r) => { releaseNext = r; });
	const chainedQueue = currentQueue.then(() => nextQueue);      // 把"我做完"挂到队尾
	fileMutationQueues.set(key, chainedQueue);
	return { key, currentQueue, chainedQueue, releaseNext };
});
…
await currentQueue;                                             // 等前面的人做完
try { return await fn(); }
finally {
	releaseNext();                                              // 放行下一个
	if (fileMutationQueues.get(key) === chainedQueue) fileMutationQueues.delete(key);   // 我是队尾就清理
}
```

- **每个文件一条 Promise 链**：同一文件的操作排队，不同文件之间仍然并行。
- **`registrationQueue` 也是一把锁**：`realpath` 是异步的，"取队尾、挂上自己"这一步必须整体串行，否则两个操作可能拿到同一个队尾。
- **key 用 `realpath`**：`./a.txt`、绝对路径和符号链接指向同一个文件时，会排进同一个队列。文件还不存在时（write 新建文件），就退回用 `resolve` 后的路径。
- Go 里用 `map[string]*sync.Mutex`，再加一把保护 map 的锁，就能实现同样的效果，比 Promise 链直观。

## 5.5 edit：精确替换，匹配在 LF 文本上做，写回时保留原换行

![pi 的 edit 工具处理流程](../images/lesson5-edit-pipeline.svg)

**为什么用"oldText → newText"，不用行号或 diff**：模型数行号不可靠，文件一改，行号就变了；模型也很难写出格式完全正确的 patch。复制一段原文再写出新内容，是模型最擅长的；唯一性检查则保证改的确实是想改的那一处。

**参数兼容**（`prepareEditArguments`，第 3 课的 `prepareArguments`）：
- 有的模型把 `edits` 发成 JSON 字符串，有的发成单个对象；
- 老版本用的是顶层的 `oldText` / `newText`。

这些都先转成 `edits: [{oldText, newText}]` 再校验：对模型宽容，对内部严格。

**核心算法 `applyEditsToNormalizedContent`**：

```ts
const normalizedEdits = edits.map((e) => ({ oldText: normalizeToLF(e.oldText), newText: normalizeToLF(e.newText) }));
// ① 空 oldText 报错
const initialMatches = normalizedEdits.map((e) => fuzzyFindText(normalizedContent, e.oldText));
const usedFuzzyMatch = initialMatches.some((m) => m.usedFuzzyMatch);
const replacementBaseContent = usedFuzzyMatch ? normalizeForFuzzyMatch(normalizedContent) : normalizedContent;

for (const edit of normalizedEdits) {
	const matchResult = fuzzyFindText(replacementBaseContent, edit.oldText);
	if (!matchResult.found) throw getNotFoundError(…);                        // ② 找不到
	const occurrences = countOccurrences(replacementBaseContent, edit.oldText);
	if (occurrences > 1) throw getDuplicateError(…, occurrences);             // ③ 不唯一
	matchedEdits.push({ editIndex, matchIndex, matchLength, newText });
}
matchedEdits.sort((a, b) => a.matchIndex - b.matchIndex);
for (let i = 1; i < matchedEdits.length; i++)                                  // ④ 排序后相邻比较，查重叠
	if (prev.matchIndex + prev.matchLength > cur.matchIndex) throw new Error(`edits[…] and edits[…] overlap …`);

const replacements = usedFuzzyMatch ? widenReplacementsToLines(…) : matchedEdits;
const newContent = applyReplacements(baseContent, replacements);              // 从后往前替换，偏移不受影响
if (baseContent === newContent) throw getNoChangeError(…);                     // ⑤ 没有变化
```

- **所有 edit 都在原文上匹配**，不是一个接一个叠加。所以 `edits[1]` 的 oldText 要写原文里的样子，不是 `edits[0]` 改完之后的样子。替换时从后往前做，前面的偏移量不会因为后面的替换而改变。
- **模糊匹配**（`normalizeForFuzzyMatch`）：精确匹配失败后，把两边都做 NFKC 规范化，去掉每行行尾空白，弯引号变直引号，各种破折号变 `-`，各种特殊空格变普通空格，然后再找。原文里的弯引号 “ ” 模型经常写成直引号 "，行尾空格也经常丢掉，这些差异不该导致"找不到"。用了模糊匹配时，`widenReplacementsToLines` 把替换范围扩到整行，只重写被改到的行，其余行保留原来的字节。
- **唯一性按模糊规范化后的文本计数**：精确匹配和模糊匹配下的判断保持一致。
- **"没有变化"也是错误**：模型以为改了，其实没改。不报错的话，模型会以为任务完成了。
- **错误信息是写给模型的修正指引**：找不到时说"必须逐字匹配，包括空白和换行"；重复时说"出现了 N 次，请多给些上下文"；重叠时说"合并成一个 edit"。

**CRLF 和 BOM**（`execute` 里）：

```ts
const { bom, text: content } = splitBom(rawContent);         // 模型不会在 oldText 里写不可见的 BOM
const normalizedContent = normalizeToLF(content);             // 模型给的 oldText 总是 LF
const { baseContent, newContent, replacements } = applyEditsToNormalizedContent(normalizedContent, edits, path);
const editDiff = generateEditDiff(path, baseContent, newContent, replacements);   // 写之前先算 diff，免得写完才失败
const finalContent = bom + (content === normalizedContent ? newContent : applyReplacementsToOriginal(content, replacements));
await ops.writeFile(absolutePath, finalContent);
```

`applyReplacementsToOriginal` 把"在 LF 文本上算出的位置"映射回原文：规范化时只有 CRLF 会改变长度（两个字符变一个），所以**原文偏移 = LF 偏移 + 它之前的 CRLF 个数**。新文本里的 `\n` 换成被替换位置所在行原来的换行符。这样 CRLF 文件改完还是 CRLF，没改的行一个字节都不变，git diff 里也只会出现真正改过的行。

给模型的结果只有 `Successfully replaced N block(s) in path.`；diff 和 patch 放在 `details` 里给界面。

## 5.6 bash：两层，失败也带着输出

![pi 的 bash 工具的两层](../images/lesson5-bash-layers.svg)

**第 1 层 `createLocalShellOperations().exec`：怎么跑进程**

```ts
const child = spawn(shellConfig.shell, [...shellConfig.args, command], {
	cwd,
	detached: process.platform !== "win32",       // Unix：新进程组，之后能 kill 整个组
	stdio: ["ignore", "pipe", "pipe"],
	windowsHide: true,                             // Windows：不弹黑窗口
});
const onAbort = () => { if (child.pid) killProcessTree(child.pid); };
if (timeoutMs !== undefined) {
	timeoutHandle = setTimeout(() => { timedOut = true; if (child.pid) killProcessTree(child.pid); }, timeoutMs);
}
child.stdout?.on("data", onData);
child.stderr?.on("data", onData);                 // 两个流交给同一个 onData，按到达顺序合并
signal.addEventListener("abort", onAbort, { once: true });

const exitCode = await waitForChildProcess(child);
if (signal?.aborted) throw new Error("aborted");
const resolvedExitCode = exitCode ?? (signalCode ? 128 + osConstants.signals[signalCode] : 1);   // 被信号杀死：128+N
if (timedOut) throw new ShellTimeoutError(timeout, …);    // message 是 "timeout:N"
return { exitCode: resolvedExitCode };
```

- **杀整棵进程树**：`bash -c "npm test"` 会启动 npm、node 等子孙进程，只杀 shell 的话，它们会变成孤儿继续运行。
- **stdout 和 stderr 合并**：模型需要看到错误出现在哪一步输出之后，分开的两段文字就看不出先后。
- **`waitForChildProcess`**：不能只等 stdout 关闭。命令启动的后台进程（比如 `server &`）继承了管道，会让管道一直开着。
- **没有默认超时**：构建和测试经常要跑很久。只有模型传了 `timeout`（单位是秒）才会设置。
- **中断和超时用 `throw` 报告**，消息分别是 `"aborted"` 和 `"timeout:N"`，由第 2 层翻译成给模型的文字。

**第 2 层 `createShellToolDefinition().execute`：怎么交给模型**

- **`OutputAccumulator`**：
  - 用流式 UTF-8 解码，一个汉字被切在两个数据块之间也不会乱码；
  - 内存里只保留尾部的滚动窗口（2 × 50KB）；
  - 输出超过限制时，完整内容写进临时文件；
  - `snapshot()` 随时给出用 `truncateTail` 截断后的内容。
- **节流**：`scheduleOutputUpdate` 保证两次 `onUpdate` 之间至少隔 `BASH_UPDATE_THROTTLE_MS`。命令可能每毫秒都在输出，每次都发 `tool_execution_update` 会压垮界面。
- **`acceptingOutput`**：结束以后到达的数据直接丢掉，和第 3 课 `acceptingUpdates` 的思路一样。
- **结局分三种**：

```ts
} catch (err) {
	const snapshot = await finishOutput();
	const { text } = formatOutput(snapshot, "");
	if (err.message === "aborted") throw new Error(appendStatus(text, "Command aborted"));
	if (err.message.startsWith("timeout:")) throw new Error(appendStatus(text, `Command timed out after ${secs} seconds`));
	throw err;
}
…
if (exitCode !== 0) {
	return { content: [{ type: "text", text: appendStatus(outputText, `Command exited with code ${exitCode}`) }],
	         details, isError: true };                       // 非 0 不是异常：返回，并标记 isError
}
return { content: [{ type: "text", text: outputText }], details };
```

- **失败也带着已有输出**：中断和超时时，把截断后的输出拼在原因前面一起抛出，模型能看到命令停在哪一步。
- **非 0 退出码返回、不抛异常**：`details`（截断信息、临时文件路径）因此能保留下来。第 3 课讲过，用 `isError: true` 报告失败的好处就在这里。
- **截断提示指向临时文件**：`[Showing lines 3001-5000 of 5000. Full output: /tmp/pi-bash-….log]`。模型想看完整输出时，可以用 read 或 grep 去查这个文件。

## 5.7 对应 goPi（次要）

goPi 的基础设施（批次 1）已经覆盖了下面这些底层部分：
- `tools/env.Env` 对应 pi 的 operations 接口：`Local` 是真实文件系统，`Memory` 用于测试。
- `tools/shell` 对应第 1 层：Git Bash 优先，退回 PowerShell；Windows 用 Job Object、Unix 用进程组杀整棵进程树；`WaitDelay` 解决后台进程占着管道的问题；按行做 GBK 解码。
- `tools/diff.Display` 对应 `generateDiffString`。

留给你写的部分：
- `truncate`（`TruncateHead` / `TruncateTail`）：Go 的 `len(s)` 就是 UTF-8 字节数；按字节截断时，用 `utf8.RuneStart` 退到字符边界。
- 四个工具的 `Execute`，以及给模型的那些提示文字。
- edit 的匹配算法（精确匹配、模糊匹配、唯一、不重叠、CRLF 映射）。
- 按文件串行化写操作的锁。

## 检验问题

1. 一个文件有 3000 行，每行大约 10 个汉字。read 不带参数时会显示多少行？`truncatedBy` 是什么？给模型的提示是哪一句？（提示：每个汉字占 3 字节。）
2. 模型对一个 CRLF 文件发了一次 edit，`edits` 有两项：第二项的 oldText 写的是第一项改完之后的文字。pi 会怎样？如果第二项写对了，写回的文件里，没改的行还是 CRLF 吗？为什么？
3. 为什么 read 一中断就可以立刻 `reject`，write 和 edit 却必须等当前的 `await` 完成后才退出？如果 edit 也改成立刻 reject，在并行执行的一批工具里会出什么问题？

---

[目录](../pi-source-tour.md) · [上一课](./lesson4-errors-and-abort.md) · [下一课](./lesson6-agent-class.md)
