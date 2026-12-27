package autostart

import (
	"strings"
	"testing"
)

func TestNormalizeActionAndScope(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"enable", "enable"},
		{"ON", "enable"},
		{"install", "enable"},
		{"disable", "disable"},
		{"off", "disable"},
		{"uninstall", "disable"},
		{"status", "status"},
		{"check", "status"},
	} {
		got, err := NormalizeAction(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeAction(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeAction("invalid"); err == nil {
		t.Fatal("非法动作应返回错误")
	}

	for _, tc := range []struct {
		in   string
		want Scope
	}{
		{"", ScopeAuto},
		{"auto", ScopeAuto},
		{"user", ScopeUser},
		{"system", ScopeSystem},
	} {
		got, err := NormalizeScope(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeScope(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeScope("bad"); err == nil {
		t.Fatal("非法作用域应返回错误")
	}
}

func TestFormatWindowsCommandAndStartupApproved(t *testing.T) {
	got := FormatWindowsCommand(`C:\Program Files\multi-share\mshare-server.exe`, []string{"-config", `C:\My Config\config.yaml`})
	want := `"C:\Program Files\multi-share\mshare-server.exe" -config "C:\My Config\config.yaml"`
	if got != want {
		t.Fatalf("FormatWindowsCommand = %q, want %q", got, want)
	}

	if IsWindowsStartupApprovedDisabled([]byte{0x02, 0x00, 0x00, 0x00}) {
		t.Fatal("0x02 应视为启用")
	}
	if !IsWindowsStartupApprovedDisabled([]byte{0x03, 0x00, 0x00, 0x00}) {
		t.Fatal("0x03 应视为禁用")
	}
	if !IsWindowsStartupApprovedDisabled([]byte{0x05, 0x00, 0x00, 0x00}) {
		t.Fatal("0x05（奇数首字节）应视为禁用")
	}
}

func TestParseWindowsSchtaskXML(t *testing.T) {
	xmlEnabled := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Settings><Enabled>true</Enabled></Settings>
  <Actions Context="Author">
    <Exec>
      <Command>"C:\Program Files\mshare-server.exe"</Command>
      <Arguments>-config "C:\etc\config.yaml"</Arguments>
    </Exec>
  </Actions>
</Task>`
	enabled, cmd, err := ParseWindowsSchtaskXML([]byte(xmlEnabled))
	if err != nil {
		t.Fatalf("ParseWindowsSchtaskXML 失败: %v", err)
	}
	if !enabled || !strings.Contains(cmd, "mshare-server.exe") || !strings.Contains(cmd, "config.yaml") {
		t.Fatalf("意外解析结果: enabled=%v cmd=%q", enabled, cmd)
	}

	xmlDisabled := strings.ReplaceAll(xmlEnabled, "<Enabled>true</Enabled>", "<Enabled>false</Enabled>")
	enabled, _, err = ParseWindowsSchtaskXML([]byte(xmlDisabled))
	if err != nil {
		t.Fatalf("ParseWindowsSchtaskXML(disabled) 失败: %v", err)
	}
	if enabled {
		t.Fatal("Enabled=false 的计划任务应解析为未启用")
	}
}

func TestRenderAndParseSystemdXDGAndLaunchd(t *testing.T) {
	spec := Spec{
		Kind:        KindServer,
		Name:        "mshare-server",
		DisplayName: "multi-share Server",
		Description: "multi-share 自部署服务端",
		ExecPath:    "/usr/local/bin/mshare-server",
		Args:        []string{"-config", "/etc/multi share/config.yaml"},
		WorkDir:     "/var/lib/multi-share",
		ServiceUser: "mshare",
	}

	unit := RenderSystemdUnit(spec, true)
	if !strings.Contains(unit, "User=mshare") || !strings.Contains(unit, "WantedBy=multi-user.target") {
		t.Fatalf("systemd unit 缺少关键字段:\n%s", unit)
	}
	execStart := ParseExecStartFromUnit(unit)
	if execStart != `/usr/local/bin/mshare-server -config "/etc/multi share/config.yaml"` {
		t.Fatalf("ParseExecStartFromUnit = %q", execStart)
	}

	desktop := RenderXDGDesktop(spec)
	enabled, cmd := ParseXDGDesktopStatus(desktop)
	if !enabled || cmd == "" {
		t.Fatalf("XDG desktop 应解析为已启用: enabled=%v cmd=%q", enabled, cmd)
	}
	disabledDesktop := desktop + "Hidden=true\n"
	if en, _ := ParseXDGDesktopStatus(disabledDesktop); en {
		t.Fatal("Hidden=true 的 .desktop 应解析为未启用")
	}
	gnomeDisabled := strings.ReplaceAll(desktop, "X-GNOME-Autostart-enabled=true", "X-GNOME-Autostart-enabled=false")
	if en, _ := ParseXDGDesktopStatus(gnomeDisabled); en {
		t.Fatal("X-GNOME-Autostart-enabled=false 的 .desktop 应解析为未启用")
	}

	plist := RenderLaunchdPlist(spec, "com.multishare.mshare-server")
	en, lcmd := ParseLaunchdPlistStatus(plist)
	if !en || !strings.Contains(lcmd, "/usr/local/bin/mshare-server") {
		t.Fatalf("launchd plist 应解析为已启用: enabled=%v cmd=%q", en, lcmd)
	}
	disabledPlist := strings.Replace(plist, "</dict>", "\t<key>Disabled</key>\n\t<true/>\n</dict>", 1)
	if en, _ := ParseLaunchdPlistStatus(disabledPlist); en {
		t.Fatal("Disabled=true 的 plist 应解析为未启用")
	}
}
