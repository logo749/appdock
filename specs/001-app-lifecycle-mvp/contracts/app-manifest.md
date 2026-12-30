# Contract: app.json 发布契约（zip 产物包）

## 包结构
```
dist.zip
├── app.json          # 必须，位于包根
├── index.html        # entry 指向的文件，必须存在
├── assets/…          # 构建产物（指纹文件名）
└── icon.svg          # 可选
```

## app.json 字段
| 字段 | 必填 | 规则 |
|---|---|---|
| name | ✅ | 必须等于目标应用 slug（`^[a-z][a-z0-9-]{1,39}$`），不等 → 422 `MANIFEST_APP_MISMATCH` |
| displayName | ✅ | 1–40 字符 |
| version | ✅ | semver（如 1.2.0）；平台另分配每应用递增整数版本号 |
| entry | ✅ | 相对路径，必须存在于包内且为 .html；默认 index.html |
| description | — | ≤200 字符 |
| icon | — | 包内相对路径，svg/png，≤100KB |
| tables | — | 字符串数组；必须 ⊆ 该应用已建表（platform.app_tables），否则 422 `TABLE_NOT_OWNED` |

## 校验规则（两通道同一实现，FR-008 / SC-007）
1. zip ≤50MB（52428800 字节），超限 413 `PAYLOAD_TOO_LARGE`（提示上限值）。
2. 解压防护：拒绝绝对路径、`..` 穿越、软链/硬链条目（`ZIP_UNSAFE_ENTRY`）。
3. app.json 缺失/JSON 非法/字段违规 → 422 `MANIFEST_INVALID`（逐字段原因）。
4. entry 不存在 → 422 `ENTRY_MISSING`。
5. tables 越权 → 422 `TABLE_NOT_OWNED`。
6. 应用不存在或非本人 → 403/404。
7. 同应用并发发布：互斥串行；后到者基于最新状态。
8. 落位原子性：临时目录解压→校验→rename 到 `versions/<n>/`→写 DB→切 `current` 软链；任一步失败 current 不变（Edge Case：中断无半成品）。

## 前端构建约定（写入 Skill conventions）
- `base: '/apps/<slug>/'`（Vite）；路由用 hash 或 basename 适配子路径。
- 数据访问一律经 `src/lib/platform.ts` SDK（token 由门户 postMessage 注入；本地 dev 用环境变量注入开发 token）。
- 构建命令 `npm run build`，产物目录 `dist/`；打包 `cd dist && zip -r ../dist.zip .`。

## 示例
```json
{
  "name": "leave-request",
  "displayName": "请假申请",
  "version": "1.0.0",
  "entry": "index.html",
  "description": "部门请假登记与统计",
  "icon": "icon.svg",
  "tables": ["leave_requests"]
}
```
