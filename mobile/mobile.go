package msharemobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/multi-share/multi-share/internal/core"
	"github.com/multi-share/multi-share/internal/localrpc"
)

type mobileConfig struct {
	Nickname   string `json:"nickname"`
	Platform   string `json:"platform"`
	DisableLAN bool   `json:"disable_lan"`
}

var (
	mu     sync.Mutex
	engine *core.Engine
	rpcSrv *localrpc.Server
)

// Start 在移动应用进程内启动 Go 核心引擎与本地回环控制面服务（仅监听 127.0.0.1:0）。
// 返回单行 JSON 握手信息：{"port":...,"token":...,"version":...,"pid":...}。
func Start(dataDir string, configJSON string) (string, error) {
	mu.Lock()
	defer mu.Unlock()

	if rpcSrv != nil {
		return rpcSrv.HandshakeJSON(), nil
	}
	if dataDir == "" {
		return "", errors.New("dataDir 不能为空")
	}

	var mc mobileConfig
	if configJSON != "" {
		_ = json.Unmarshal([]byte(configJSON), &mc)
	}
	eng, err := core.New(core.Options{
		DataDir:    dataDir,
		Nickname:   mc.Nickname,
		Platform:   mc.Platform,
		DisableLAN: mc.DisableLAN,
	})
	if err != nil {
		return "", err
	}
	if err := eng.Start(); err != nil {
		_ = eng.Close()
		return "", err
	}
	srv, err := localrpc.Start(eng, func() {
		_ = Stop()
	})
	if err != nil {
		_ = eng.Close()
		return "", err
	}
	engine = eng
	rpcSrv = srv
	return srv.HandshakeJSON(), nil
}

// Stop 优雅关闭移动进程内嵌核心与本地控制面服务。
func Stop() error {
	mu.Lock()
	srv := rpcSrv
	eng := engine
	rpcSrv = nil
	engine = nil
	mu.Unlock()

	var err error
	if srv != nil {
		err = srv.Close(context.Background())
	}
	if eng != nil {
		if e := eng.Close(); e != nil && err == nil {
			err = e
		}
	}
	return err
}

// IsRunning 返回移动核心是否正在运行。
func IsRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	return rpcSrv != nil
}
