// Package version 集中维护构建版本、发布号与构建元信息，支持打包时通过 -ldflags 注入。
package version

var (
	Version   = "4.0.0-dev.1"
	Release   = ""
	Commit    = ""
	BuildTime = ""
)

func Display() string {
	if Release != "" {
		return Release
	}
	return Version
}
