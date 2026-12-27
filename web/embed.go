package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var rawFS embed.FS

// StaticFS 返回去除了 static 前缀的静态资源文件系统，供 go:embed 内嵌服务使用。
func StaticFS() fs.FS {
	sub, err := fs.Sub(rawFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
