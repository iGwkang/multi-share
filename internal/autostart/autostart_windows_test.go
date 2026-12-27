//go:build windows

package autostart

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsUserRegistryRoundTripAndStartupApproved(t *testing.T) {
	origRun := windowsRunKeyPath
	origApproved := windowsStartupApprovedKeyPath
	base := fmt.Sprintf(`Software\multi-share-autostart-test-%d`, os.Getpid())
	windowsRunKeyPath = base + `\Run`
	windowsStartupApprovedKeyPath = base + `\StartupApproved\Run`
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, windowsStartupApprovedKeyPath)
		_ = registry.DeleteKey(registry.CURRENT_USER, base+`\StartupApproved`)
		_ = registry.DeleteKey(registry.CURRENT_USER, windowsRunKeyPath)
		_ = registry.DeleteKey(registry.CURRENT_USER, base)
		windowsRunKeyPath = origRun
		windowsStartupApprovedKeyPath = origApproved
	})

	spec := Spec{
		Kind:     KindCLI,
		Name:     "multi-share-cli-test",
		ExecPath: `C:\Test Dir\mshare.exe`,
		Args:     []string{"serve"},
		Scope:    ScopeUser,
	}

	// 1. 初始应为未启用
	st, err := Query(spec)
	if err != nil {
		t.Fatalf("初始 Query 失败: %v", err)
	}
	if st.Enabled {
		t.Fatalf("初始状态应为 false，实际: %+v", st)
	}

	// 2. 开启后真实状态应为 true
	st, err = Enable(spec)
	if err != nil {
		t.Fatalf("Enable 失败: %v", err)
	}
	if !st.Enabled || st.Command != `"C:\Test Dir\mshare.exe" serve` {
		t.Fatalf("Enable 后状态不符: %+v", st)
	}

	// 3. 模拟用户在 Windows 任务管理器中禁用启动项（StartupApproved 首字节为 0x03）
	ak, _, err := registry.CreateKey(registry.CURRENT_USER, windowsStartupApprovedKeyPath, registry.SET_VALUE)
	if err != nil {
		t.Fatalf("创建模拟 StartupApproved 键失败: %v", err)
	}
	_ = ak.SetBinaryValue(spec.Name, []byte{0x03, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	_ = ak.Close()

	st, err = Query(spec)
	if err != nil {
		t.Fatalf("模拟禁用后 Query 失败: %v", err)
	}
	if st.Enabled {
		t.Fatalf("任务管理器禁用后真实状态必须为 false，实际: %+v", st)
	}

	// 4. 再次 Enable 应清除 StartupApproved 禁用覆盖并恢复真实开启状态
	st, err = Enable(spec)
	if err != nil {
		t.Fatalf("重新 Enable 失败: %v", err)
	}
	if !st.Enabled {
		t.Fatalf("重新 Enable 后状态应恢复为 true，实际: %+v", st)
	}

	// 5. Disable 后真实状态应为 false
	st, err = Disable(spec)
	if err != nil {
		t.Fatalf("Disable 失败: %v", err)
	}
	if st.Enabled || st.Command != "" {
		t.Fatalf("Disable 后状态应为 false 且命令清空，实际: %+v", st)
	}
}
