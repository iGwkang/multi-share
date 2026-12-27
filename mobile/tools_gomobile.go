//go:build tools

package msharemobile

// 显式锁定 golang.org/x/mobile/bind 供 gomobile bind 使用。
import _ "golang.org/x/mobile/bind"
