// Package locales 是全部界面文字的唯一来源（R-009）：每种语言一个 JSON 文件，键按含义分组。
// 改动后运行 go run ./tools/i18n，更新 Go 与 TypeScript 的入口。
package locales

import "embed"

//go:embed *.json
var FS embed.FS
