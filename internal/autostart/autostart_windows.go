//go:build windows

package autostart

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	windowsRunKeyPath             = `Software\Microsoft\Windows\CurrentVersion\Run`
	windowsStartupApprovedKeyPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

func isWindowsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func resolveWindowsScope(spec Spec) Scope {
	if spec.Scope == ScopeUser || spec.Scope == ScopeSystem {
		return spec.Scope
	}
	if spec.Kind == KindServer && isWindowsElevated() {
		return ScopeSystem
	}
	return ScopeUser
}

func windowsTaskName(spec Spec) string {
	return `multi-share\` + spec.Name
}

func enablePlatform(spec Spec) (Status, error) {
	scope := resolveWindowsScope(spec)
	if scope == ScopeSystem {
		if err := enableWindowsSystemTask(spec); err != nil {
			return Status{}, err
		}
		return queryWindowsSystemTask(spec)
	}
	if err := enableWindowsUserRegistry(spec); err != nil {
		return Status{}, err
	}
	return queryWindowsUserRegistry(spec)
}

func disablePlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		// 自动模式下同时清理用户级与系统级（有权限时）的登记项，避免残留
		_ = disableWindowsUserRegistry(spec)
		if isWindowsElevated() {
			_ = disableWindowsSystemTask(spec)
		}
		return queryPlatform(spec)
	}
	scope := resolveWindowsScope(spec)
	if scope == ScopeSystem {
		if err := disableWindowsSystemTask(spec); err != nil {
			return Status{}, err
		}
		return queryWindowsSystemTask(spec)
	}
	if err := disableWindowsUserRegistry(spec); err != nil {
		return Status{}, err
	}
	return queryWindowsUserRegistry(spec)
}

func queryPlatform(spec Spec) (Status, error) {
	if spec.Scope == ScopeAuto && spec.Kind == KindServer {
		// 服务端在自动作用域下优先返回当前已启用的真实项（先查系统计划任务，再查用户注册表）
		if sysSt, err := queryWindowsSystemTask(spec); err == nil && sysSt.Enabled {
			return sysSt, nil
		}
		if usrSt, err := queryWindowsUserRegistry(spec); err == nil && (usrSt.Enabled || usrSt.Command != "") {
			return usrSt, nil
		}
		if isWindowsElevated() {
			return queryWindowsSystemTask(spec)
		}
		return queryWindowsUserRegistry(spec)
	}
	if resolveWindowsScope(spec) == ScopeSystem {
		return queryWindowsSystemTask(spec)
	}
	return queryWindowsUserRegistry(spec)
}

func enableWindowsUserRegistry(spec Spec) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开 Windows 启动项注册表失败: %w", err)
	}
	defer key.Close()

	cmd := FormatWindowsCommand(spec.ExecPath, spec.Args)
	if err := key.SetStringValue(spec.Name, cmd); err != nil {
		return fmt.Errorf("写入 Windows 启动项失败: %w", err)
	}

	// 若用户此前在任务管理器中禁用过该启动项，删除 StartupApproved 禁用覆盖记录
	if approved, err := registry.OpenKey(registry.CURRENT_USER, windowsStartupApprovedKeyPath, registry.SET_VALUE); err == nil {
		_ = approved.DeleteValue(spec.Name)
		_ = approved.Close()
	}
	return nil
}

func disableWindowsUserRegistry(spec Spec) error {
	if key, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE); err == nil {
		err = key.DeleteValue(spec.Name)
		_ = key.Close()
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("删除 Windows 启动项失败: %w", err)
		}
	} else if !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("打开 Windows 启动项注册表失败: %w", err)
	}

	if approved, err := registry.OpenKey(registry.CURRENT_USER, windowsStartupApprovedKeyPath, registry.SET_VALUE); err == nil {
		_ = approved.DeleteValue(spec.Name)
		_ = approved.Close()
	}
	return nil
}

func queryWindowsUserRegistry(spec Spec) (Status, error) {
	st := Status{
		Enabled:    false,
		Scope:      ScopeUser,
		Backend:    "windows-registry",
		TargetPath: `HKCU\` + windowsRunKeyPath + `\` + spec.Name,
	}

	key, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKeyPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return st, nil
		}
		return st, fmt.Errorf("读取 Windows 启动项注册表失败: %w", err)
	}
	defer key.Close()

	val, _, err := key.GetStringValue(spec.Name)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return st, nil
		}
		return st, fmt.Errorf("读取 Windows 启动项值失败: %w", err)
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return st, nil
	}
	st.Command = val

	if approved, err := registry.OpenKey(registry.CURRENT_USER, windowsStartupApprovedKeyPath, registry.QUERY_VALUE); err == nil {
		raw, _, bErr := approved.GetBinaryValue(spec.Name)
		_ = approved.Close()
		if bErr == nil && IsWindowsStartupApprovedDisabled(raw) {
			st.Enabled = false
			st.Detail = "启动项已在 Windows 任务管理器/系统设置中被禁用"
			return st, nil
		}
	}

	st.Enabled = true
	return st, nil
}

func enableWindowsSystemTask(spec Spec) error {
	taskName := windowsTaskName(spec)
	tr := FormatWindowsCommand(spec.ExecPath, spec.Args)
	args := []string{
		"/Create",
		"/F",
		"/TN", taskName,
		"/SC", "ONSTART",
		"/RU", "SYSTEM",
		"/RL", "HIGHEST",
		"/TR", tr,
	}
	out, err := exec.Command("schtasks", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("创建 Windows 系统计划任务失败（需管理员权限，或改用 -autostart-scope user）: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if spec.StartNow {
		_ = exec.Command("schtasks", "/Run", "/TN", taskName).Run()
	}
	return nil
}

func disableWindowsSystemTask(spec Spec) error {
	taskName := windowsTaskName(spec)
	if _, err := exec.Command("schtasks", "/Query", "/TN", taskName).CombinedOutput(); err != nil {
		return nil
	}
	out, err := exec.Command("schtasks", "/Delete", "/F", "/TN", taskName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("删除 Windows 系统计划任务失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func queryWindowsSystemTask(spec Spec) (Status, error) {
	taskName := windowsTaskName(spec)
	st := Status{
		Enabled:    false,
		Scope:      ScopeSystem,
		Backend:    "windows-schtasks",
		TargetPath: `TaskScheduler:\` + taskName,
	}
	out, err := exec.Command("schtasks", "/Query", "/TN", taskName, "/XML").Output()
	if err != nil {
		return st, nil
	}
	enabled, cmd, parseErr := ParseWindowsSchtaskXML(out)
	if parseErr != nil {
		st.Enabled = true
		st.Detail = "任务已存在（XML 解析回退）"
		return st, nil
	}
	st.Enabled = enabled
	st.Command = cmd
	if !enabled {
		st.Detail = "计划任务存在但在 Windows 任务计划程序中处于禁用状态"
	}
	return st, nil
}
