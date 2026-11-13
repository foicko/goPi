/**
 * 【学习导读】packages/coding-agent/src/core/tools/powershell.ts —— powershell 工具 → goPi `tools/`（Windows）
 *
 * PowerShell 工具复用了 bash.ts 的全部框架（createShellToolDefinition），只换了"怎么启动 shell"。
 * 这是一个很好的抽象示范：工具的通用部分（超时、截断、流式输出、杀进程树）和具体 shell 分离。
 *
 * 两个 Windows 专属的坑，goPi 在这台 Windows 机器上都会遇到：
 *   1. 输出编码：在命令前加 [Console]::OutputEncoding=UTF8，否则中文 Windows 上输出是 GBK/CP936，读出来是乱码；
 *   2. 退出码：Windows PowerShell 5.1 会把重定向的 stderr 变成错误记录并把 $? 设为 false，
 *      导致 `git push 2>&1` 明明成功了也返回 1。所以在命令后追加一段脚本修正退出码。
 *
 * 带【注】的中文注释是 goPi 加的学习注释，其余英文注释是 pi 原文。
 */
import { win32 } from "node:path";
import { getPowerShellConfig } from "../../utils/shell.ts";
import {
	type BashOperations,
	type BashSpawnContext,
	type BashSpawnHook,
	type BashToolDetails,
	type BashToolInput,
	type BashToolOptions,
	type createBashTool,
	createLocalShellOperations,
	createShellToolDefinition,
	type ShellToolConfig,
} from "./bash.ts";
import { wrapToolDefinition } from "./tool-definition-wrapper.ts";

const UTF8_OUTPUT_PREFIX = "try { [Console]::OutputEncoding=[System.Text.Encoding]::UTF8 } catch {}\n";

// Windows PowerShell 5.1 turns redirected native stderr into error records and sets $? to false, so
// `git push 2>&1 | Select-Object -Last 3` exits 1 although git exited 0 (#8842). PowerShell 7 does not.
// Exit 0 when the last failure is only such a record and the native command exited 0; otherwise keep the
// -Command rule: 0 when the last statement succeeded, 1 when it failed. The lone `;` keeps an unfinished last
// statement, such as `Get-ChildItem |`, a parse error instead of continuing into the suffix and running.
const WINDOWS_POWERSHELL_EXIT_SUFFIX =
	'\n;\nif ($?) { exit 0 }\nif (($LASTEXITCODE -eq 0) -and ("$($Error[0].FullyQualifiedErrorId)" -like "NativeCommandError*")) { exit 0 }\nexit 1';

export const powershellToolSystemPromptContribution = {
	snippet: "Execute PowerShell commands",
	guidelines: ["You can inspect PI_* environment variables for current model and session details."],
} as const;

export type PowerShellOperations = BashOperations;
export type PowerShellSpawnContext = BashSpawnContext;
export type PowerShellSpawnHook = BashSpawnHook;
export type PowerShellToolDetails = BashToolDetails;
export type PowerShellToolInput = BashToolInput;

export interface PowerShellToolOptions
	extends Pick<BashToolOptions, "operations" | "exposeSessionEnvironment" | "spawnHook"> {}

// 【注】本地执行：给命令加上 UTF-8 前缀和（仅 5.1 需要的）退出码修正后缀，再交给通用的 shell 执行器。
export function createLocalPowerShellOperations(): PowerShellOperations {
	return {
		exec: async (command, cwd, options) => {
			const shellConfig = getPowerShellConfig();
			// A final backtick would continue the user's last line into the suffix, so leave such commands unchanged.
			const suffix =
				win32.basename(shellConfig.shell).toLowerCase() === "powershell.exe" && !command.endsWith("`")
					? WINDOWS_POWERSHELL_EXIT_SUFFIX
					: "";
			return createLocalShellOperations("PowerShell", () => shellConfig).exec(
				`${UTF8_OUTPUT_PREFIX}${command}${suffix}`,
				cwd,
				options,
			);
		},
	};
}

// 【注】工具配置：名字、给 UI 的提示符、给 system prompt 的说明、超长输出临时文件的前缀。
const powershellToolConfig: ShellToolConfig = {
	name: "powershell",
	label: "powershell",
	shellName: "PowerShell",
	prompt: "PS>",
	promptSnippet: powershellToolSystemPromptContribution.snippet,
	promptGuidelines: powershellToolSystemPromptContribution.guidelines,
	tempFilePrefix: "pi-powershell",
};

export function createPowerShellToolDefinition(
	cwd: string,
	options?: PowerShellToolOptions,
): ReturnType<typeof createShellToolDefinition> {
	return createShellToolDefinition(cwd, powershellToolConfig, {
		...options,
		operations: options?.operations ?? createLocalPowerShellOperations(),
	});
}

export function createPowerShellTool(cwd: string, options?: PowerShellToolOptions): ReturnType<typeof createBashTool> {
	const definition = createPowerShellToolDefinition(cwd, options);
	const tool = wrapToolDefinition(definition);
	Object.assign(tool, {
		promptSnippet: definition.promptSnippet,
		promptGuidelines: definition.promptGuidelines,
	});
	return tool;
}
