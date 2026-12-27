package autostart

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrUnsupportedPlatform 表示当前操作系统不支持自动配置开机自启动。
var ErrUnsupportedPlatform = errors.New("当前操作系统不支持开机自启动配置")

// Scope 表示自启动作用域。
type Scope string

const (
	ScopeAuto   Scope = "auto"
	ScopeUser   Scope = "user"
	ScopeSystem Scope = "system"
)

// Kind 表示目标程序角色。
type Kind string

const (
	KindCLI    Kind = "cli"
	KindServer Kind = "server"
)

// Spec 描述要配置开机自启动的程序与参数。
type Spec struct {
	Kind        Kind
	Name        string
	DisplayName string
	Description string
	ExecPath    string
	Args        []string
	WorkDir     string
	Scope       Scope
	ServiceUser string
	StartNow    bool
}

// Status 表示从操作系统真实读取到的自启动配置状态。
type Status struct {
	Enabled    bool   `json:"enabled"`
	Scope      Scope  `json:"scope"`
	Backend    string `json:"backend"`
	TargetPath string `json:"target_path"`
	Command    string `json:"command,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// NormalizeAction 规范化命令行动作名，支持 enable/on、disable/off 与 status。
func NormalizeAction(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "enable", "on", "install":
		return "enable", nil
	case "disable", "off", "uninstall", "remove":
		return "disable", nil
	case "status", "check":
		return "status", nil
	default:
		return "", fmt.Errorf("不支持的自启动动作 %q（可选: status | enable | disable）", raw)
	}
}

// NormalizeScope 规范化自启动作用域参数。
func NormalizeScope(raw string) (Scope, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return ScopeAuto, nil
	case "user":
		return ScopeUser, nil
	case "system":
		return ScopeSystem, nil
	default:
		return "", fmt.Errorf("不支持的自启动作用域 %q（可选: auto | user | system）", raw)
	}
}

// PrepareSpec 补全可执行路径、工作目录与默认字段。
func PrepareSpec(spec Spec) (Spec, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return spec, errors.New("自启动项名称不能为空")
	}
	if spec.Scope == "" {
		spec.Scope = ScopeAuto
	}
	if spec.ExecPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return spec, fmt.Errorf("解析当前可执行文件路径失败: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			exe = resolved
		}
		spec.ExecPath = exe
	}
	absExe, err := filepath.Abs(spec.ExecPath)
	if err != nil {
		return spec, fmt.Errorf("转换可执行文件绝对路径失败: %w", err)
	}
	spec.ExecPath = absExe
	if spec.WorkDir != "" {
		absWD, err := filepath.Abs(spec.WorkDir)
		if err != nil {
			return spec, fmt.Errorf("转换工作目录绝对路径失败: %w", err)
		}
		spec.WorkDir = absWD
	}
	if spec.DisplayName == "" {
		spec.DisplayName = spec.Name
	}
	if spec.Description == "" {
		spec.Description = spec.DisplayName
	}
	return spec, nil
}

// Enable 开启开机自启动并回读系统真实状态。
func Enable(spec Spec) (Status, error) {
	prepared, err := PrepareSpec(spec)
	if err != nil {
		return Status{}, err
	}
	return enablePlatform(prepared)
}

// Disable 关闭开机自启动并回读系统真实状态。
func Disable(spec Spec) (Status, error) {
	prepared, err := PrepareSpec(spec)
	if err != nil {
		return Status{}, err
	}
	return disablePlatform(prepared)
}

// Query 查询操作系统中的真实开机自启动状态。
func Query(spec Spec) (Status, error) {
	prepared, err := PrepareSpec(spec)
	if err != nil {
		return Status{}, err
	}
	return queryPlatform(prepared)
}

// PlatformName 返回当前运行时操作系统标识。
func PlatformName() string {
	return runtime.GOOS
}

// FormatWindowsCommand 生成供 Windows 注册表/计划任务使用的带引号命令行。
func FormatWindowsCommand(execPath string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quoteWindowsArg(execPath))
	for _, a := range args {
		parts = append(parts, quoteWindowsArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	escaped := strings.ReplaceAll(arg, `"`, `\"`)
	return `"` + escaped + `"`
}

// IsWindowsStartupApprovedDisabled 判断 StartupApproved\Run 的二进制值是否表示已在任务管理器禁用。
// Windows 约定首字节为奇数（如 0x03、0x05）表示禁用，偶数（如 0x02、0x06）表示启用。
func IsWindowsStartupApprovedDisabled(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	return (raw[0] & 0x01) == 1
}

type schtaskXML struct {
	Settings struct {
		Enabled string `xml:"Enabled"`
	} `xml:"Settings"`
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

// ParseWindowsSchtaskXML 解析 `schtasks /Query /XML` 输出（不受系统语言影响）。
func ParseWindowsSchtaskXML(raw []byte) (enabled bool, command string, err error) {
	text := decodePossibleUTF16XML(raw)
	var doc schtaskXML
	if err := xml.Unmarshal([]byte(text), &doc); err != nil {
		return false, "", err
	}
	enabled = !strings.EqualFold(strings.TrimSpace(doc.Settings.Enabled), "false")
	if len(doc.Actions.Exec) > 0 {
		ex := doc.Actions.Exec[0]
		command = strings.TrimSpace(strings.TrimSpace(ex.Command) + " " + strings.TrimSpace(ex.Arguments))
	}
	return enabled, command, nil
}

func decodePossibleUTF16XML(raw []byte) string {
	// Windows schtasks /XML 默认输出 UTF-16LE（带 FF FE BOM）
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		raw = raw[2:]
		u16 := make([]rune, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			r := rune(uint16(raw[i]) | (uint16(raw[i+1]) << 8))
			u16 = append(u16, r)
		}
		s := string(u16)
		// Go xml.Unmarshal 仅支持 UTF-8 声明，移除 UTF-16 编码头
		s = strings.Replace(s, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)
		s = strings.Replace(s, `encoding="utf-16"`, `encoding="UTF-8"`, 1)
		return s
	}
	s := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	s = strings.Replace(s, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)
	s = strings.Replace(s, `encoding="utf-16"`, `encoding="UTF-8"`, 1)
	return s
}

// RenderSystemdUnit 生成 Linux systemd unit 文件内容。
func RenderSystemdUnit(spec Spec, systemScope bool) string {
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=" + sanitizeSingleLine(spec.Description) + "\n")
	if systemScope {
		b.WriteString("After=network-online.target\n")
		b.WriteString("Wants=network-online.target\n")
	} else {
		b.WriteString("After=network.target\n")
	}
	b.WriteString("\n[Service]\n")
	b.WriteString("Type=simple\n")
	if systemScope && strings.TrimSpace(spec.ServiceUser) != "" {
		b.WriteString("User=" + sanitizeSingleLine(spec.ServiceUser) + "\n")
	}
	if strings.TrimSpace(spec.WorkDir) != "" {
		b.WriteString("WorkingDirectory=" + quoteSystemdArg(spec.WorkDir) + "\n")
	}
	b.WriteString("ExecStart=" + formatSystemdExecStart(spec.ExecPath, spec.Args) + "\n")
	b.WriteString("Restart=on-failure\n")
	b.WriteString("RestartSec=3\n")
	b.WriteString("\n[Install]\n")
	if systemScope {
		b.WriteString("WantedBy=multi-user.target\n")
	} else {
		b.WriteString("WantedBy=default.target\n")
	}
	return b.String()
}

// ParseExecStartFromUnit 从 systemd unit 文件提取 ExecStart 命令行。
func ParseExecStartFromUnit(content string) string {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ExecStart=") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "ExecStart="))
		}
	}
	return ""
}

func formatSystemdExecStart(execPath string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quoteSystemdArg(execPath))
	for _, a := range args {
		parts = append(parts, quoteSystemdArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteSystemdArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"'\\") {
		return arg
	}
	escaped := strings.ReplaceAll(arg, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// RenderXDGDesktop 生成 Linux XDG Autostart .desktop 文件内容。
func RenderXDGDesktop(spec Spec) string {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Version=1.0\n")
	b.WriteString("Name=" + sanitizeSingleLine(spec.DisplayName) + "\n")
	b.WriteString("Comment=" + sanitizeSingleLine(spec.Description) + "\n")
	b.WriteString("Exec=" + formatSystemdExecStart(spec.ExecPath, spec.Args) + "\n")
	if strings.TrimSpace(spec.WorkDir) != "" {
		b.WriteString("Path=" + sanitizeSingleLine(spec.WorkDir) + "\n")
	}
	b.WriteString("Terminal=false\n")
	b.WriteString("X-GNOME-Autostart-enabled=true\n")
	return b.String()
}

// ParseXDGDesktopStatus 解析 XDG .desktop 自启动文件的真实开关状态与启动命令。
func ParseXDGDesktopStatus(content string) (enabled bool, command string) {
	enabled = true
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "Exec":
			command = v
		case "Hidden":
			if strings.EqualFold(v, "true") {
				enabled = false
			}
		case "X-GNOME-Autostart-enabled":
			if strings.EqualFold(v, "false") {
				enabled = false
			}
		}
	}
	if command == "" {
		enabled = false
	}
	return enabled, command
}

// RenderLaunchdPlist 生成 macOS launchd plist 文件内容。
func RenderLaunchdPlist(spec Spec, label string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString("<dict>\n")
	b.WriteString("\t<key>Label</key>\n")
	b.WriteString("\t<string>" + xmlEscape(label) + "</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n")
	b.WriteString("\t<array>\n")
	b.WriteString("\t\t<string>" + xmlEscape(spec.ExecPath) + "</string>\n")
	for _, a := range spec.Args {
		b.WriteString("\t\t<string>" + xmlEscape(a) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	if strings.TrimSpace(spec.WorkDir) != "" {
		b.WriteString("\t<key>WorkingDirectory</key>\n")
		b.WriteString("\t<string>" + xmlEscape(spec.WorkDir) + "</string>\n")
	}
	b.WriteString("\t<key>RunAtLoad</key>\n")
	b.WriteString("\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n")
	b.WriteString("\t<true/>\n")
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
}

// ParseLaunchdPlistStatus 解析 macOS launchd plist 的真实自启动状态与命令。
func ParseLaunchdPlistStatus(content string) (enabled bool, command string) {
	dec := xml.NewDecoder(strings.NewReader(content))
	var currentKey string
	var runAtLoad bool
	var disabled bool
	var inProgramArgs bool
	var progArgs []string
	var singleProgram string

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var k string
				if dec.DecodeElement(&k, &t) == nil {
					currentKey = strings.TrimSpace(k)
				}
			case "true":
				if currentKey == "RunAtLoad" {
					runAtLoad = true
				} else if currentKey == "Disabled" {
					disabled = true
				}
				currentKey = ""
			case "false":
				if currentKey == "RunAtLoad" {
					runAtLoad = false
				} else if currentKey == "Disabled" {
					disabled = false
				}
				currentKey = ""
			case "array":
				if currentKey == "ProgramArguments" {
					inProgramArgs = true
				}
			case "string":
				var s string
				if dec.DecodeElement(&s, &t) == nil {
					if inProgramArgs {
						progArgs = append(progArgs, s)
					} else if currentKey == "Program" {
						singleProgram = s
						currentKey = ""
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "array" && inProgramArgs {
				inProgramArgs = false
				currentKey = ""
			}
		}
	}

	if len(progArgs) > 0 {
		command = formatSystemdExecStart(progArgs[0], progArgs[1:])
	} else if singleProgram != "" {
		command = quoteSystemdArg(singleProgram)
	}
	return runAtLoad && !disabled && command != "", command
}

func sanitizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
