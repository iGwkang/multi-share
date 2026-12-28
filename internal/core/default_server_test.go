package core

import (
	"context"
	"testing"
)

func TestDefaultBuiltinServerSeededOnceAndRespectsDeletion(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// 1. 首次初始化节点身份时，应自动内置默认服务端
	eng1, err := New(Options{
		DataDir:    dir,
		Nickname:   "新设备",
		DisableLAN: true,
	})
	if err != nil {
		t.Fatalf("首次初始化引擎失败: %v", err)
	}
	srvs, err := eng1.DB().ListServers(ctx)
	if err != nil {
		t.Fatalf("读取服务端列表失败: %v", err)
	}
	if len(srvs) != 1 {
		t.Fatalf("期望首次初始化内置 1 个默认服务端，实际: %d", len(srvs))
	}
	if srvs[0].BaseURL != DefaultServerURL || srvs[0].Name != DefaultServerName || !srvs[0].Enabled {
		t.Fatalf("内置默认服务端属性不符合预期: %+v", srvs[0])
	}

	// 2. 用户主动删除内置服务端后，再次打开同一数据目录不应强行恢复
	if err := eng1.RemoveServer(ctx, srvs[0].ServerID); err != nil {
		t.Fatalf("删除默认服务端失败: %v", err)
	}
	_ = eng1.Close()

	eng2, err := New(Options{
		DataDir:    dir,
		DisableLAN: true,
	})
	if err != nil {
		t.Fatalf("二次初始化引擎失败: %v", err)
	}
	defer eng2.Close()

	srvs2, err := eng2.DB().ListServers(ctx)
	if err != nil {
		t.Fatalf("二次读取服务端列表失败: %v", err)
	}
	if len(srvs2) != 0 {
		t.Fatalf("用户删除内置服务端后重启不应恢复，实际数量: %d", len(srvs2))
	}
}

func TestDisableDefaultServerOptionAndEnv(t *testing.T) {
	ctx := context.Background()

	engOpt, err := New(Options{
		DataDir:              t.TempDir(),
		DisableLAN:           true,
		DisableDefaultServer: true,
	})
	if err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	defer engOpt.Close()
	if srvs, _ := engOpt.DB().ListServers(ctx); len(srvs) != 0 {
		t.Fatalf("DisableDefaultServer=true 时不应内置默认服务端，实际: %d", len(srvs))
	}

	t.Setenv("MSHARE_DISABLE_DEFAULT_SERVER", "1")
	engEnv, err := New(Options{
		DataDir:    t.TempDir(),
		DisableLAN: true,
	})
	if err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	defer engEnv.Close()
	if srvs, _ := engEnv.DB().ListServers(ctx); len(srvs) != 0 {
		t.Fatalf("MSHARE_DISABLE_DEFAULT_SERVER=1 时不应内置默认服务端，实际: %d", len(srvs))
	}
}
