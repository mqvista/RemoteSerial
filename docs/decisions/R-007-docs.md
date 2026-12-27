# R-007 文档与工程结构

> 状态：已接受 ｜ 日期：2026-12-27

## 决定

1. 沿用 sysmac-op 的文档分工：`README.md` 讲用法，`AGENTS.md` 放工作规则，`docs/architecture.md` 一页地图，`docs/plan.md` 一页计划，`docs/decisions/` 每条决定一个文件，`docs/` 下的专题页只记代码里读不出的事。
2. 打包文件都在 `deploy/<平台>`。`deploy/install.sh` 的位置不能动：已发布的程序与说明里写着它的网址。
3. 前端 `web/src` 按职责分目录：`api`（接口与数据结构）、`stores`（全局状态）、`i18n`、`layout`、`pages`（与路由一一对应）、`ui`（通用控件）、`utils`，以及按对象分的 `serial`、`remote`、`tailscale`、`settings`。导入一律用 `@/`，提交前过类型检查。
4. 做完一块、测试通过就提交；用户要求时才推送、发版（2026-12-27 改，原为要求时才提交）。

## 转折

- 2026-12-27：原有三份计划文档（开发方案与计划、OpenWrt 版本计划、Photonicat 小屏幕计划）混着决定、过程与过期内容；有效的决定转为 R-001、R-008，外部事实转为 `docs/photonicat.md`，未验证的事项转入 `docs/plan.md`，原文件删除，历史在 git 里。
