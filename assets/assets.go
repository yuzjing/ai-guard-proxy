// assets/assets.go
package assets

import "embed"

// FS 内嵌所有静态资源 (模板、图标、脚本等)
//
//go:embed *
var FS embed.FS
