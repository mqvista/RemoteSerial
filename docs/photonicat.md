# Photonicat 2 小屏幕

在机身小屏幕上增加一页 RemoteSerial 状态，不改原厂页面，移除后恢复原样。实现见 `internal/photonicat`，状态文件见 `internal/app/statusfile.go`。本页只记代码里读不出的外部事实。

## 原厂屏幕程序

来自 [photonicat2_mini_display](https://github.com/photonicat/photonicat2_mini_display)，套件与服务名 `pcat2-display-mini`。

| 项目 | 事实 |
|---|---|
| 屏幕 | 172×320，按键翻页 |
| 本机接口 | `127.0.0.1:8081`，只接受本机连接，不需要登录 |
| 用户配置 | `/etc/pcat2_mini_display-user_config.json`，深度合并到内置默认配置之上 |
| 页面 | `display_template.elements.page0 … pageN`；同名页面整页覆盖默认页，页数等于页面个数 |
| GPS 页 | 默认的最后一页。程序把「最后一页且含 `Gps*` 数据键」当作 GPS 页，没有 GPS 时隐藏它，所以我们的页要插在它前面 |
| 自定义数据 | `custom_metrics.sources`，类型有 `command`、`http_poll`、`http_endpoint`、`env`、`json_file` |

数据用 `json_file`：一个来源可对应多个数据键，不起进程也不走网络。`command` 与 `http_poll` 一个来源只对应一个键；UCI 会磨损闪存。

## 待实机确认

- 在原厂网页修改并保存屏幕设置后，我们的页面与数据来源是否保留。
- 页面在实际屏幕上的排版是否超宽。
- GPS 页启用时的翻页顺序。
