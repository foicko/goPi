/**
 * 【学习导读】packages/coding-agent/src/core/tools/file-mutation-queue.ts —— 按文件串行化写操作 → goPi `tools/`
 *
 * 问题：agent 默认并行执行一批工具调用。如果模型在同一条回复里对同一个文件发了两个 edit，
 * 并发执行会互相覆盖（都读到旧内容、各改各的、后写的赢）。
 * 解法：每个文件一条 Promise 链，同一文件的操作排队，不同文件仍然并行。
 * key 用 realpath，保证通过不同路径（相对/绝对/符号链接）访问同一个文件时也能排到同一个队列。
 *
 * Go 对应：map[string]*sync.Mutex（外加一把保护 map 的锁），用完后按引用计数清理。
 * 比 Promise 链直观得多。
 *
 * 带【注】的中文注释是 goPi 加的学习注释，其余英文注释是 pi 原文。
 */
import { realpath } from "node:fs/promises";
import { resolve } from "node:path";

const fileMutationQueues = new Map<string, Promise<void>>();
let registrationQueue = Promise.resolve();

function isMissingPathError(error: unknown): boolean {
	return (
		typeof error === "object" &&
		error !== null &&
		"code" in error &&
		(error.code === "ENOENT" || error.code === "ENOTDIR")
	);
}

async function getMutationQueueKey(filePath: string): Promise<string> {
	const resolvedPath = resolve(filePath);
	try {
		return await realpath(resolvedPath);
	} catch (error) {
		if (isMissingPathError(error)) {
			return resolvedPath;
		}
		throw error;
	}
}

/**
 * Serialize file mutation operations targeting the same file.
 * Operations for different files still run in parallel.
 */
export async function withFileMutationQueue<T>(filePath: string, fn: () => Promise<T>): Promise<T> {
	// 【注】实现技巧：每个操作创建一个"下一个"Promise（nextQueue），挂到当前队列尾部；
	// 自己先 await 前一个（currentQueue），做完后 releaseNext() 放行下一个。
	// registrationQueue 保证"取队列尾 + 挂上自己"这一步本身也是串行的（因为 realpath 是异步的）。
	const registration = registrationQueue.then(async () => {
		const key = await getMutationQueueKey(filePath);
		const currentQueue = fileMutationQueues.get(key) ?? Promise.resolve();

		let releaseNext!: () => void;
		const nextQueue = new Promise<void>((resolveQueue) => {
			releaseNext = resolveQueue;
		});
		const chainedQueue = currentQueue.then(() => nextQueue);
		fileMutationQueues.set(key, chainedQueue);

		return { key, currentQueue, chainedQueue, releaseNext };
	});
	registrationQueue = registration.then(
		() => undefined,
		() => undefined,
	);

	const { key, currentQueue, chainedQueue, releaseNext } = await registration;
	await currentQueue;
	try {
		return await fn();
	} finally {
		releaseNext();
		if (fileMutationQueues.get(key) === chainedQueue) {
			fileMutationQueues.delete(key);
		}
	}
}
