//go:build windows && cgo

// Package wincompat 提供 Windows 构建所需的底层兼容支持。
// 当前主要包含 emutls 兼容层，使预编译的 duckdb 库可以在新版 MinGW-w64 下链接并运行。
package wincompat

import "C"
