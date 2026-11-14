// vite build 会清空 dist/，这里把占位的 .keep 放回去：仓库只提交这个文件，
// 保证没有构建过前端时 `go build` 的 go:embed 也能找到 dist 目录。
import { writeFileSync } from "node:fs";

writeFileSync(new URL("../dist/.keep", import.meta.url), "");
