// Package appdock 内嵌开发接入包源文件（skill/ 与模板源码子集）。
// 模板仅嵌源码与配置，排除 node_modules/dist/package-lock.json（离线物料另带依赖快照，T029）。
package appdock

import "embed"

// SkillFS 接入包文本源（SKILL.md/conventions.md/mcp-config.json.tmpl）。
//
//go:embed skill/SKILL.md skill/conventions.md skill/mcp-config.json.tmpl
var SkillFS embed.FS

// TemplateFS 应用模板源码子集（zip 内以 template/ 前缀分发）。
//
//go:embed template/app/src template/app/app.json template/app/components.json template/app/index.html template/app/package.json template/app/tsconfig.json template/app/vite.config.ts
var TemplateFS embed.FS
